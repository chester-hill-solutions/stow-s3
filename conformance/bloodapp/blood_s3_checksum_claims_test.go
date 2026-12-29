package bloodapp

import (
	"encoding/xml"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

const (
	claimAlgorithm = "X-Amz-Checksum-Algorithm"
	claimSDK       = "X-Amz-Sdk-Checksum-Algorithm"
	claimType      = "X-Amz-Checksum-Type"
	claimCRC       = "X-Amz-Checksum-Crc32"
	helloCRC       = "NhCmhg==" // CRC32 of "hello"
)

func TestBloodS3ChecksumClaims(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, backend := range []string{"native", "workspace"} {
		t.Run(backend, func(t *testing.T) {
			fields, bucket := bloodS3MutationFixture(t, binary, backend)
			t.Run("init", func(t *testing.T) {
				key := bucket + "/init"
				migrationRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "prior"}, 200)
				init := bloodS3Request{method: "POST", path: key + "?uploads"}
				checkRejectedClaims(t, fields, init, []checksumRefusal{
					{map[string]string{claimAlgorithm: "CRC32", claimType: "COMPOSITE"}, "NotImplemented"},
					{map[string]string{claimAlgorithm: "CRC64NVME", claimType: "COMPOSITE"}, "NotImplemented"},
					{map[string]string{claimAlgorithm: "CRC32", claimCRC: "AAAAAA=="}, ""},
					{map[string]string{claimCRC: helloCRC}, ""},
				})
				_, raw := migrationRequest(t, fields, bloodS3Request{method: "GET", path: bucket + "?uploads"}, 200)
				var list struct {
					XMLName xml.Name `xml:"ListMultipartUploadsResult"`
					IDs     []string `xml:"Upload>UploadId"`
				}
				bloodMust(t, xml.Unmarshal([]byte(raw), &list), "list uploads after rejected initiation")
				bloodCheck(t, len(list.IDs) == 0, "rejected initiation leaked uploads: %v", list.IDs)
				checkClaimTarget(t, fields, key, "prior")
			})
			t.Run("copy", func(t *testing.T) {
				source, key := bucket+"/source", bucket+"/copy"
				migrationRequest(t, fields, bloodS3Request{method: "PUT", path: source, body: "hello"}, 200)
				migrationRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "prior"}, 200)
				copyRequest := bloodS3Request{method: "PUT", path: key, headers: map[string]string{"X-Amz-Copy-Source": source}}
				hoisted := copyRequest
				hoisted.path += "?X-Amz-Checksum-Crc32=AAAAAA%3D%3D"
				migrationRequest(t, fields, hoisted, 501)
				checkRejectedClaims(t, fields, copyRequest, []checksumRefusal{
					{map[string]string{"Content-MD5": "AAAAAAAAAAAAAAAAAAAAAA=="}, "NotImplemented"},
					{map[string]string{claimAlgorithm: "CRC32"}, ""},
					{map[string]string{claimSDK: "CRC32"}, ""},
					{map[string]string{claimCRC: helloCRC}, ""},
					{map[string]string{claimCRC: "AAAAAA=="}, ""},
					{map[string]string{claimType: "FULL_OBJECT"}, ""},
				})
				checkClaimTarget(t, fields, key, "prior")
				migrationRequest(t, fields, copyRequest, 200)
				checkClaimTarget(t, fields, key, "hello")
			})
			t.Run("multipart", func(t *testing.T) {
				checkMultipartClaimRetry(t, fields, bucket+"/checked", map[string]string{claimAlgorithm: "CRC32"})
			})
			t.Run("sdk", func(t *testing.T) {
				checkMultipartClaimRetry(t, fields, bucket+"/sdk", map[string]string{claimSDK: "CRC32"})
			})
			t.Run("crc64", func(t *testing.T) { checkSDKFullObject(t, fields, bucket) })
			t.Run("undeclared", func(t *testing.T) {
				checkMultipartClaimRetry(t, fields, bucket+"/plain", nil)
			})
		})
	}
}

type checksumRefusal struct {
	headers map[string]string
	code    string // Empty when the contract requires refusal without specifying the error.
}

func checkRejectedClaims(t *testing.T, fields map[string]string, spec bloodS3Request, extra []checksumRefusal) {
	t.Helper()
	common := []checksumRefusal{
		{map[string]string{claimAlgorithm: "BOGUS"}, ""},
		{map[string]string{claimSDK: "BOGUS"}, ""},
		{map[string]string{claimAlgorithm: "CRC32,CRC32"}, "InvalidArgument"},
		{map[string]string{claimAlgorithm: "CRC32", claimSDK: "SHA256"}, "InvalidArgument"},
		{map[string]string{claimAlgorithm: "SHA256", claimCRC: helloCRC}, "InvalidArgument"},
		{map[string]string{claimCRC: "not-base64!"}, ""},
		{map[string]string{"X-Amz-Checksum-Bogus": helloCRC}, "InvalidArgument"},
	}
	for _, tc := range append(common, extra...) {
		for name, value := range spec.headers {
			tc.headers[name] = value
		}
		request := spec
		request.headers = tc.headers
		resp, raw := bloodSignedRequest(t, fields, request)
		var failure struct {
			XMLName xml.Name `xml:"Error"`
			Code    string
		}
		err := xml.Unmarshal([]byte(raw), &failure)
		valid := resp.StatusCode == 400 && (failure.Code == "InvalidArgument" || failure.Code == "BadDigest") ||
			resp.StatusCode == 501 && failure.Code == "NotImplemented"
		if err != nil || !valid || (tc.code != "" && failure.Code != tc.code) || strings.Contains(raw, "<UploadId>") {
			t.Errorf("%s %s %v: expected checksum refusal %q, got %s %s", spec.method, spec.path, tc.headers, tc.code, resp.Status, raw)
		}
	}
}

func checkClaimTarget(t *testing.T, fields map[string]string, key, want string) {
	t.Helper()
	_, body := migrationRequest(t, fields, bloodS3Request{method: "GET", path: key}, 200)
	bloodCheck(t, body == want, "%s: got %q, want %q", key, body, want)
}

func checkMultipartClaimRetry(t *testing.T, fields map[string]string, key string, init map[string]string) {
	t.Helper()
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "prior"}, 200)
	_, raw := migrationRequest(t, fields, bloodS3Request{method: "POST", path: key + "?uploads", headers: init}, 200)
	var upload struct {
		ID string `xml:"UploadId"`
	}
	bloodMust(t, xml.Unmarshal([]byte(raw), &upload), "decode initiation")
	bloodCheck(t, upload.ID != "", "missing upload ID: %s", raw)
	path := key + "?uploadId=" + upload.ID
	part := bloodS3Request{method: "PUT", path: path + "&partNumber=1", body: "hello world"}
	if init != nil {
		part.headers = map[string]string{claimSDK: "CRC32", claimCRC: "DUoRhQ=="}
	}
	resp, _ := migrationRequest(t, fields, part, 200)
	etag := resp.Header.Get("ETag")
	bloodCheck(t, etag != "", "missing original part ETag")
	if init[claimAlgorithm] != "" {
		// The digest matches "hello", so an ignored type would replace part 1.
		replacement := bloodS3Request{method: "PUT", path: part.path, body: "hello"}
		checkRejectedClaims(t, fields, replacement, []checksumRefusal{
			{map[string]string{claimCRC: helloCRC, claimType: "COMPOSITE"}, "NotImplemented"},
			{map[string]string{claimCRC: "AAAAAA=="}, "BadDigest"},
		})
	}
	complete := bloodS3Request{method: "POST", path: path,
		body: "<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>" + etag + "</ETag></Part></CompleteMultipartUpload>"}
	wrongPart := complete
	wrongPart.body = strings.Replace(complete.body, "</Part>", "<ChecksumCRC32>AAAAAA==</ChecksumCRC32></Part>", 1)
	_, refused := migrationRequest(t, fields, wrongPart, 400)
	bloodCheck(t, strings.Contains(refused, "<Code>BadDigest</Code>"), "wrong part checksum: %s", refused)
	checkRejectedClaims(t, fields, complete, []checksumRefusal{
		{map[string]string{"Content-MD5": "AAAAAAAAAAAAAAAAAAAAAA=="}, "BadDigest"},
		{map[string]string{claimType: "COMPOSITE"}, "NotImplemented"},
	})
	checkClaimTarget(t, fields, key, "prior")
	// Retry using the original ETag and only the declaration, without a digest.
	complete.body = strings.Replace(complete.body, "</Part>", "<ChecksumCRC32>DUoRhQ==</ChecksumCRC32></Part>", 1)
	complete.headers = init
	resp, _ = migrationRequest(t, fields, complete, 200)
	if init != nil {
		bloodCheck(t, resp.Header.Get(claimCRC) == "DUoRhQ==" && resp.Header.Get(claimType) == "FULL_OBJECT", "retry checksum: %v", resp.Header)
	}
	checkClaimTarget(t, fields, key, "hello world")
}

func TestBloodS3RunThroughChecksumClaims(t *testing.T) {
	fields, _ := startTestBlood(t, bloodRunThroughEnv("http://127.0.0.1:1"), "serve", "--port=0",
		"--mode=run-through", "--offline", "--data-dir", t.TempDir(), "--cache-dir", t.TempDir())
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket"}, 200)
	key := "/bucket/object"
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: key, body: "prior"}, 200)
	alg := map[string]string{claimAlgorithm: "CRC32"}
	_, raw := migrationRequest(t, fields, bloodS3Request{method: "POST", path: key + "?uploads", headers: alg}, 200)
	var upload struct {
		ID string `xml:"UploadId"`
	}
	bloodMust(t, xml.Unmarshal([]byte(raw), &upload), "decode initiation")
	path := key + "?uploadId=" + upload.ID
	part, _ := migrationRequest(t, fields, bloodS3Request{method: "PUT", path: path + "&partNumber=1", body: "hello"}, 200)
	complete := bloodS3Request{method: "POST", path: path,
		body: "<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>" + part.Header.Get("ETag") + "</ETag></Part></CompleteMultipartUpload>"}
	for _, claim := range []map[string]string{{claimType: "FULL_OBJECT"}, {claimCRC: helloCRC}} {
		complete.headers = claim
		migrationRequest(t, fields, complete, 501)
		checkClaimTarget(t, fields, key, "prior")
	}
	complete.headers = alg
	migrationRequest(t, fields, complete, 200)
	checkClaimTarget(t, fields, key, "hello")
}

func checkSDKFullObject(t *testing.T, fields map[string]string, bucket string) {
	t.Helper()
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	b, k := aws.String(strings.TrimPrefix(bucket, "/")), aws.String("sdk-crc64")
	ctx := t.Context()
	const digest = "M3eFcAZSQlc=" // CRC64NVME of hello
	init, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: b, Key: k, ChecksumAlgorithm: types.ChecksumAlgorithmCrc64nvme, ChecksumType: types.ChecksumTypeFullObject,
	})
	bloodMust(t, err, "initiate CRC64NVME")
	part, err := client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: b, Key: k, UploadId: init.UploadId, PartNumber: aws.Int32(1), Body: strings.NewReader("hello"), ChecksumCRC64NVME: aws.String(digest),
	})
	bloodMust(t, err, "upload CRC64NVME")
	input := &s3.CompleteMultipartUploadInput{
		Bucket: b, Key: k, UploadId: init.UploadId, ChecksumType: types.ChecksumTypeFullObject, ChecksumCRC64NVME: aws.String("AAAAAAAAAAA="),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{
			PartNumber: aws.Int32(1), ETag: part.ETag, ChecksumCRC64NVME: aws.String(digest),
		}}},
	}
	_, err = client.CompleteMultipartUpload(ctx, input)
	bloodCheck(t, bloodAPIErrorCode(t, err) == "BadDigest", "wrong CRC64NVME: %v", err)
	input.ChecksumCRC64NVME = aws.String(digest)
	out, err := client.CompleteMultipartUpload(ctx, input)
	bloodMust(t, err, "retry CRC64NVME")
	bloodCheck(t, aws.ToString(out.ChecksumCRC64NVME) == digest && out.ChecksumType == types.ChecksumTypeFullObject, "completion checksum")
	checkClaimTarget(t, fields, bucket+"/sdk-crc64", "hello")
}
