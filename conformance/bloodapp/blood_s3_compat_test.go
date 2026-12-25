package bloodapp

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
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
		req.Header.Set(name, value)
	}
	req.Header.Set("X-Amz-Content-Sha256", "UNSIGNED-PAYLOAD")
	creds := aws.Credentials{AccessKeyID: fields["access_key"], SecretAccessKey: fields["secret_key"]}
	bloodMust(t, v4.NewSigner().SignHTTP(context.Background(), creds, req, "UNSIGNED-PAYLOAD", "s3", "us-east-1", time.Now()), "sign "+spec.method+" "+spec.path)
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
