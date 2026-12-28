package bloodapp

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	aws "github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
)

type bloodS3Request struct {
	method  string
	path    string
	body    string
	headers map[string]string
}

func bloodSignedRequest(t *testing.T, fields map[string]string, spec bloodS3Request) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(spec.method, fields["endpoint"]+spec.path, strings.NewReader(spec.body))
	bloodMust(t, err, "build "+spec.method+" "+spec.path)
	for name, value := range spec.headers {
		req.Header.Add(name, value)
	}
	payload := req.Header.Get("X-Amz-Content-Sha256")
	if payload == "" {
		payload = "UNSIGNED-PAYLOAD"
		req.Header.Set("X-Amz-Content-Sha256", payload)
	}
	creds := aws.Credentials{AccessKeyID: fields["access_key"], SecretAccessKey: fields["secret_key"]}
	// Match the S3 SDK: req.URL already contains the escaped key.
	signer := v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true })
	bloodMust(t, signer.SignHTTP(context.Background(), creds, req, payload, "s3", "us-east-1", time.Now()), "sign "+spec.method+" "+spec.path)
	resp, err := http.DefaultClient.Do(req)
	bloodMust(t, err, spec.method+" "+spec.path)
	raw, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	bloodMust(t, err, "read "+spec.method+" "+spec.path)
	return resp, string(raw)
}

func TestBloodS3CompatibilityRefusals(t *testing.T) {
	fields, _ := startTestBlood(t, nil, "serve", "--port", "0", "--backend", "memory", "--admin-token", "admin-secret")

	resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: "/bucket"})
	bloodCheck(t, resp.StatusCode == http.StatusOK, "create bucket status=%d body=%s", resp.StatusCode, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: "/bucket/target", body: "original"})
	bloodCheck(t, resp.StatusCode == http.StatusOK, "seed target status=%d body=%s", resp.StatusCode, body)

	refusals := []struct {
		name   string
		spec   bloodS3Request
		code   string
		status int
	}{
		{"put versioning", bloodS3Request{method: http.MethodPut, path: "/bucket?versioning", body: "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>"}, "NotImplemented", http.StatusNotImplemented},
		{"list versions", bloodS3Request{method: http.MethodGet, path: "/bucket?versions"}, "NotImplemented", http.StatusNotImplemented},
		{"versionId", bloodS3Request{method: http.MethodGet, path: "/bucket/target?versionId=abc"}, "InvalidArgument", http.StatusBadRequest},
		{"delete bucket ?delete", bloodS3Request{method: http.MethodDelete, path: "/bucket?delete"}, "NotImplemented", http.StatusNotImplemented},
		{"list-type", bloodS3Request{method: http.MethodGet, path: "/bucket?list-type=1"}, "InvalidArgument", http.StatusBadRequest},
		{"kms", bloodS3Request{method: http.MethodPut, path: "/bucket/new", body: "data", headers: map[string]string{"X-Amz-Server-Side-Encryption": "aws:kms"}}, "InvalidArgument", http.StatusBadRequest},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			resp, body := bloodSignedRequest(t, fields, tc.spec)
			bloodCheck(t, resp.StatusCode == tc.status && strings.Contains(body, "<Code>"+tc.code+"</Code>"), "status=%d body=%s want %d %s", resp.StatusCode, body, tc.status, tc.code)
		})
	}

	for i, header := range []string{"Cache-Control", "Content-Disposition", "Content-Encoding", "Content-Language", "Expires"} {
		t.Run("metadata "+header, func(t *testing.T) {
			key := "metadata-" + string(rune('a'+i))
			resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: "/bucket/" + key, body: "must not publish", headers: map[string]string{header: "value"}})
			bloodCheck(t, resp.StatusCode == http.StatusNotImplemented && strings.Contains(body, "<Code>NotImplemented</Code>"), "status=%d body=%s", resp.StatusCode, body)
			resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: "/bucket/" + key})
			bloodCheck(t, resp.StatusCode == http.StatusNotFound, "refused object status=%d body=%s", resp.StatusCode, body)
		})
	}
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: "/bucket/target", body: "replacement", headers: map[string]string{"Cache-Control": "no-store"}})
	bloodCheck(t, resp.StatusCode == http.StatusNotImplemented, "overwrite metadata status=%d body=%s", resp.StatusCode, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: "/bucket/target", headers: map[string]string{"Cache-Control": "no-store"}})
	bloodCheck(t, resp.StatusCode == http.StatusOK && body == "original", "read with metadata header status=%d body=%q", resp.StatusCode, body)

	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: "/bucket?location"})
	var location struct {
		XMLName xml.Name `xml:"LocationConstraint"`
		Value   string   `xml:",chardata"`
	}
	bloodCheck(t, resp.StatusCode == http.StatusOK && xml.Unmarshal([]byte(body), &location) == nil && location.XMLName.Local == "LocationConstraint" && location.Value == "", "location status=%d body=%s", resp.StatusCode, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: "/missing?location"})
	bloodCheck(t, resp.StatusCode == http.StatusNotFound && strings.Contains(body, "<Code>NoSuchBucket</Code>"), "missing location status=%d body=%s", resp.StatusCode, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: "/bucket?list-type=2"})
	bloodCheck(t, resp.StatusCode == http.StatusOK && strings.Contains(body, "<Key>target</Key>"), "v2 list status=%d body=%s", resp.StatusCode, body)
}

func TestBloodS3ReadAndCopyConditions(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	t.Run("native", func(t *testing.T) {
		fields, bucket := bloodS3MutationFixture(t, binary, "native")
		bloodCheckReadAndCopyConditions(t, fields, bucket)
	})
	t.Run("workspace", func(t *testing.T) {
		fields, bucket := bloodS3MutationFixture(t, binary, "workspace")
		bloodCheckReadAndCopyConditions(t, fields, bucket)
	})
	t.Run("run-through", func(t *testing.T) {
		endpoint, creds := startTestUpstream(t)
		up := s3TestClient(endpoint, creds.AccessKeyID, creds.SecretAccessKey)
		bloodClientCreateBucket(t, t.Context(), up, "bucket")
		bloodClientPut(t, t.Context(), up, "source", "payload")
		fields, client := bloodLiveServer(t, endpoint, t.TempDir(), t.TempDir())
		bloodClientCreateBucket(t, t.Context(), client, "bucket")
		bloodCheckReadConditions(t, fields, "/bucket/source")
	})
}

func bloodCheckReadAndCopyConditions(t *testing.T, fields map[string]string, bucket string) {
	t.Helper()
	source := bucket + "/source"
	resp, raw := bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: source, body: "payload"})
	bloodCheck(t, resp.StatusCode == 200, "seed %s: %s", resp.Status, raw)
	bloodCheckReadConditions(t, fields, source)
	for _, header := range []string{"If-Match", "If-None-Match"} {
		resp, raw = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: bucket + "/dest", headers: map[string]string{
			"x-amz-copy-source": source, header: "*",
		}})
		bloodCheck(t, resp.StatusCode == 501 && strings.Contains(raw, "NotImplemented"), "copy with %s: %s %s", header, resp.Status, raw)
	}
	for _, headers := range []map[string]string{
		{"x-amz-copy-source": source, "x-amz-metadata-directive": "unknown"},
		{"x-amz-copy-source": source + "%ZZ"},
		{"x-amz-copy-source": strings.Replace(source[1:], "/", "%2F", 1)},
		{"x-amz-meta-": "empty name"},
		{"x-amz-meta-test": strings.Repeat("a", 2049-len("x-amz-meta-test"))},
		{"x-amz-copy-source": source, "x-amz-metadata-directive": "REPLACE", "x-amz-meta-test": strings.Repeat("b", 2048)},
	} {
		resp, raw = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: bucket + "/dest", headers: headers})
		bloodCheck(t, resp.StatusCode == 400 && strings.Contains(raw, "InvalidArgument"), "bad write headers %.80v: %s %s", headers, resp.Status, raw)
	}
	resp, raw = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPost, path: bucket + "/dest?uploads", headers: map[string]string{
		"x-amz-meta-test": strings.Repeat("a", 2048),
	}})
	bloodCheck(t, resp.StatusCode == 400 && strings.Contains(raw, "InvalidArgument"), "multipart metadata: %s %s", resp.Status, raw)
	for _, header := range []string{"x-amz-copy-source-if-modified-since", "x-amz-copy-source-if-unmodified-since"} {
		resp, raw = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodPut, path: bucket + "/dest", headers: map[string]string{
			"x-amz-copy-source": source, header: "invalid",
		}})
		bloodCheck(t, resp.StatusCode == 412 && strings.Contains(raw, "PreconditionFailed"), "copy with %s: %s %s", header, resp.Status, raw)
	}
	resp, _ = bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodGet, path: bucket + "/dest"})
	bloodCheck(t, resp.StatusCode == 404, "refused copy published destination: %s", resp.Status)
}

func bloodCheckReadConditions(t *testing.T, fields map[string]string, path string) {
	t.Helper()
	resp, _ := bloodSignedRequest(t, fields, bloodS3Request{method: http.MethodHead, path: path})
	etag, modified := resp.Header.Get("ETag"), resp.Header.Get("Last-Modified")
	bloodCheck(t, resp.StatusCode == 200 && etag != "" && modified != "", "validators: %s %s %s", resp.Status, etag, modified)
	past := time.Unix(0, 0).UTC().Format(http.TimeFormat)
	for _, tc := range []struct {
		headers map[string]string
		status  int
	}{
		{map[string]string{"If-Modified-Since": modified}, 304},
		{map[string]string{"If-Unmodified-Since": past}, 412},
		{map[string]string{"If-Modified-Since": "invalid"}, 412},
		{map[string]string{"If-Unmodified-Since": "Thu, 01 Jan 9999 00:00:00 GMT"}, 200},
		{map[string]string{"If-None-Match": etag, "Range": "bytes=1-2"}, 304},
		{map[string]string{"If-Match": etag, "If-Unmodified-Since": past}, 200},
		{map[string]string{"If-None-Match": `"other"`, "If-Modified-Since": modified}, 200},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			got, raw := bloodSignedRequest(t, fields, bloodS3Request{method: method, path: path, headers: tc.headers})
			bloodCheck(t, got.StatusCode == tc.status, "%s %v: got %s want %d", method, tc.headers, got.Status, tc.status)
			if tc.status == 304 {
				bloodCheck(t, raw == "" && got.Header.Get("ETag") == etag && got.Header.Get("Last-Modified") == modified && got.Header.Get("X-Amz-Checksum-Crc32") == "", "304 validators: %v %q", got.Header, raw)
			}
		}
	}
}

func TestBloodS3MutationInputs(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, backend := range []string{"native", "workspace"} {
		t.Run(backend, func(t *testing.T) {
			fields, bucket := bloodS3MutationFixture(t, binary, backend)
			t.Run("routing", func(t *testing.T) { bloodCheckBucketRouting(t, fields, bucket) })
			t.Run("delete", func(t *testing.T) { bloodCheckDeleteXML(t, fields, bucket) })
			t.Run("selectors", func(t *testing.T) { bloodCheckUploadSelectors(t, fields, bucket) })
			t.Run("multipart", func(t *testing.T) { bloodCheckMultipartXML(t, fields, bucket) })
		})
	}
}

func bloodCheckBucketRouting(t *testing.T, fields map[string]string, bucket string) {
	t.Helper()
	for _, tc := range []struct {
		method, path, code string
		status             int
	}{
		{"GET", "/?acl", "NotImplemented", 501},
		{"POST", "/", "InvalidRequest", 400},
		{"POST", bucket, "InvalidRequest", 400},
		{"POST", bucket + "?unknown", "InvalidRequest", 400},
		{"POST", bucket + "/key", "MethodNotAllowed", 405},
	} {
		resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: tc.method, path: tc.path})
		if resp.StatusCode != tc.status || !strings.Contains(body, "<Code>"+tc.code+"</Code>") {
			t.Errorf("%s %s: got %s %s, want %d %s", tc.method, tc.path, resp.Status, body, tc.status, tc.code)
		}
	}
}

func bloodS3MutationFixture(t *testing.T, binary, backend string) (map[string]string, string) {
	t.Helper()
	if backend == "native" {
		fields, _ := startTestBlood(t, nil, "serve", "--port=0", "--memory")
		resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket"})
		bloodCheck(t, resp.StatusCode == 200, "create bucket: %s %s", resp.Status, body)
		return fields, "/bucket"
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	fields := map[string]string{"endpoint": ready["endpoint"].(string), "access_key": ready["access_key_id"].(string), "secret_key": ready["secret_access_key"].(string)}
	return fields, "/" + fixture.bucket
}

func bloodCheckDeleteXML(t *testing.T, fields map[string]string, bucket string) {
	t.Helper()
	spec := bloodS3Request{method: "POST", path: bucket + "?delete"}
	key := bucket + "/keep"
	for _, payload := range []string{
		`<Delete><Object><Key>keep</Key></Object>`,
		`<BadRoot><Object><Key>keep</Key></Object></BadRoot>`,
		`<Delete><Object><Key>keep</Key></Object><Quiet>sometimes</Quiet></Delete>`,
		`<Delete><Object><Key>keep</Key></Object><Object><Key>&unknown;</Key></Object></Delete>`,
		`<Delete><Object><Key>keep</Key></Object><Object><Key></Key></Object></Delete>`,
	} {
		bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "original"})
		spec.body = payload
		resp, body := bloodSignedRequest(t, fields, spec)
		if resp.StatusCode != 400 {
			t.Errorf("invalid batch %q returned %s %s", payload, resp.Status, body)
		}
		resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: key})
		if resp.StatusCode != 200 || body != "original" {
			t.Errorf("invalid batch %q changed target: %s %s", payload, resp.Status, body)
		}
	}
	resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: bucket + "/a%20b", body: "delete me"})
	bloodCheck(t, resp.StatusCode == 200, "seed escaped key: %s %s", resp.Status, body)
	spec.body = `<?xml version="1.0"?><Delete xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><!--<Key>keep</Key>--><Object><Key>a&#x20;b</Key></Object><Quiet>1</Quiet></Delete>`
	resp, body = bloodSignedRequest(t, fields, spec)
	bloodCheck(t, resp.StatusCode == 200 && !strings.Contains(body, "<Deleted>"), "quiet delete: %s %s", resp.Status, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: bucket + "/a%20b"})
	bloodCheck(t, resp.StatusCode == 404, "numeric character reference did not select the key: %s %s", resp.Status, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: key})
	bloodCheck(t, resp.StatusCode == 200 && body == "original", "comment selected a key")
}

func bloodCheckMultipartXML(t *testing.T, fields map[string]string, bucket string) {
	t.Helper()
	key := bucket + "/upload"
	resp, body := bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "prior"})
	bloodCheck(t, resp.StatusCode == 200, "seed destination: %s %s", resp.Status, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: "POST", path: key + "?uploads", headers: map[string]string{"X-Amz-Checksum-Algorithm": "CRC32"}})
	var created struct {
		UploadID string `xml:"UploadId"`
	}
	bloodCheck(t, resp.StatusCode == 200 && xml.Unmarshal([]byte(body), &created) == nil && created.UploadID != "", "create upload: %s %s", resp.Status, body)
	path := key + "?uploadId=" + created.UploadID
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: path + "&partNumber=1", body: "part"})
	bloodCheck(t, resp.StatusCode == 200, "upload part: %s %s", resp.Status, body)
	etag := resp.Header.Get("ETag")
	// A server without UploadPartCopy must not replace an existing part with
	// the empty request body. The final completion still uses the first ETag.
	for _, headers := range []map[string]string{
		{"X-Amz-Copy-Source": bucket + "/published"},
		{"X-Amz-Copy-Source": bucket + "/published", "X-Amz-Copy-Source-Range": "bytes=0-2"},
	} {
		got, raw := bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: path + "&partNumber=1", headers: headers})
		if got.StatusCode != 501 || !strings.Contains(raw, "<Code>NotImplemented</Code>") {
			t.Errorf("unsupported part copy: %s %s", got.Status, raw)
		}
	}
	for _, query := range []string{"partNumber=1", "uploads", "delete"} {
		got, raw := bloodSignedRequest(t, fields, bloodS3Request{method: "DELETE", path: path + "&" + query})
		if got.StatusCode != 400 || !strings.Contains(raw, "<Code>InvalidArgument</Code>") {
			t.Errorf("ambiguous abort %s: %s %s", query, got.Status, raw)
		}
	}
	for _, query := range []string{"max-parts=0", "max-parts=1001", "max-parts=", "max-parts=1&max-parts=2", "part-number-marker=-1", "part-number-marker=no", "part-number-marker=10001"} {
		resp, raw := bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: path + "&" + query})
		if resp.StatusCode != 400 || !strings.Contains(raw, "InvalidArgument") {
			t.Errorf("%s: %s %s", query, resp.Status, raw)
		}
	}
	valid := "<Part><ETag>" + etag + "</ETag><PartNumber>1</PartNumber></Part>"
	completion := bloodS3Request{method: "POST", path: path, body: "<CompleteMultipartUpload>" + valid + "</CompleteMultipartUpload>"}
	completion.headers = map[string]string{"X-Amz-Checksum-Type": "COMPOSITE"}
	resp, body = bloodSignedRequest(t, fields, completion)
	bloodCheck(t, resp.StatusCode == 501 && strings.Contains(body, "NotImplemented"), "composite checksum: %s %s", resp.Status, body)
	for _, invalid := range []string{
		"<CompleteMultipartUpload>" + valid,
		"<CompleteMultipartUpload><Part><PartNumber>1</PartNumber></Part><Part><ETag>" + etag + "</ETag></Part></CompleteMultipartUpload>",
		"<CompleteMultipartUpload>" + valid + "<Part><PartNumber>2</PartNumber></Part></CompleteMultipartUpload>",
	} {
		resp, raw := bloodSignedRequest(t, fields, bloodS3Request{method: "POST", path: path, body: invalid})
		bloodCheck(t, resp.StatusCode == 400, "invalid completion: %s %s", resp.Status, raw)
	}
	completion.headers = map[string]string{
		"X-Amz-Checksum-Type": "FULL_OBJECT", "X-Amz-Checksum-Algorithm": "CRC32",
		"X-Amz-Checksum-Sha256": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}
	resp, body = bloodSignedRequest(t, fields, completion)
	bloodCheck(t, resp.StatusCode == 400, "conflicting checksum published: %s %s", resp.Status, body)
	resp, body = bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: key})
	bloodCheck(t, resp.StatusCode == 200 && body == "prior", "refused completion changed target: %s %s", resp.Status, body)
	completion.headers = map[string]string{"X-Amz-Checksum-Algorithm": "CRC32"}
	resp, body = bloodSignedRequest(t, fields, completion)
	bloodCheck(t, resp.StatusCode == 200, "retained upload: %s %s", resp.Status, body)
}

func bloodCheckUploadSelectors(t *testing.T, fields map[string]string, bucket string) {
	t.Helper()
	key := bucket + "/published"
	for _, tc := range []struct{ method, query string }{
		{"DELETE", "uploads"},
		{"DELETE", "uploadid=other"},
		{"DELETE", "partnumber=1"},
		{"DELETE", "list-type=2"},
		{"PUT", "list-type=2&uploads"},
		{"PUT", "Location"},
		{"PUT", "uploadId=missing&uploadId=other"},
		{"PUT", "partNumber=1&partNumber=2&uploadId=missing"},
		{"DELETE", "versionid=other"},
		{"DELETE", "partNumber=1"},
		{"PUT", "uploads"},
		{"DELETE", "uploadId="},
		{"DELETE", "uploadId=&uploadId=elsewhere"},
		{"PUT", "partNumber=1&uploadId="},
		{"PUT", "partNumber=1"},
		{"PUT", "partNumber=0&uploadId=missing"},
		{"PUT", "partNumber=10001&uploadId=missing"},
	} {
		resp, _ := bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "retained"})
		bloodCheck(t, resp.StatusCode == 200, "seed: %s", resp.Status)
		spec := bloodS3Request{method: tc.method, path: key + "?" + tc.query}
		resp, raw := bloodSignedRequest(t, fields, spec)
		if resp.StatusCode != 400 && resp.StatusCode != 404 {
			t.Errorf("invalid multipart selector %v: %s %s", tc, resp.Status, raw)
		}
		resp, raw = bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: key})
		if resp.StatusCode != 200 || raw != "retained" {
			t.Errorf("invalid multipart selector %v changed object: %s %s", tc, resp.Status, raw)
		}
	}
	// A COPY selector on a different method must not fall through to DELETE.
	// A signed empty header fails authentication before operation selection.
	for _, tc := range []struct {
		method  string
		headers map[string]string
		status  int
	}{
		{"DELETE", map[string]string{"X-Amz-Copy-Source": key}, 400},
		{"PUT", map[string]string{"X-Amz-Copy-Source": ""}, 403},
		{"PUT", map[string]string{"X-Amz-Copy-Source": key + "?versionId=missing"}, 400},
		{"PUT", map[string]string{"X-Amz-Copy-Source": key, "x-amz-copy-source": key + "-other"}, 400},
	} {
		resp, raw := bloodSignedRequest(t, fields, bloodS3Request{
			method: tc.method, path: key, body: "wrong", headers: tc.headers,
		})
		bloodCheck(t, resp.StatusCode == tc.status, "ambiguous %s %v: %s %s", tc.method, tc.headers, resp.Status, raw)
		resp, raw = bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: key})
		bloodCheck(t, resp.StatusCode == 200 && raw == "retained", "invalid copy changed object: %s %s", resp.Status, raw)
	}
	// A percent-encoded question mark is part of a literal object key.
	literal := key + "%3FversionId%3Dliteral"
	resp, _ := bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: literal, body: "literal"})
	bloodCheck(t, resp.StatusCode == 200, "literal source: %s", resp.Status)
	resp, raw := bloodSignedRequest(t, fields, bloodS3Request{method: "PUT", path: key,
		headers: map[string]string{"X-Amz-Copy-Source": literal}})
	bloodCheck(t, resp.StatusCode == 200, "copy literal: %s %s", resp.Status, raw)
	resp, raw = bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: key})
	bloodCheck(t, resp.StatusCode == 200 && raw == "literal", "copied literal: %s %s", resp.Status, raw)
}
