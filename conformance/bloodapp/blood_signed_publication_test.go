package bloodapp

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Exercise both explicit SigV4 payload hashes and the unsigned-payload path.
// A well-formed signature over the wrong hash is not proof of the body.
func TestBloodSignedPublication(t *testing.T) {
	dir := t.TempDir()
	args := []string{"serve", "--port=0", "--data-dir", dir}
	fields, process := startTestBlood(t, nil, args...)
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/bucket"}, 200)
	original := strings.Repeat("verified\x00", 8192)
	digest := sha256.Sum256([]byte(original))
	hex := fmt.Sprintf("%x", digest)
	sum := base64.StdEncoding.EncodeToString(digest[:])
	for _, tc := range []struct {
		name, body, payload, checksum string
		status                        int
	}{
		{"signed", original, hex, sum, 200},
		{"swapped", strings.Repeat("tampered\x00", 8192), hex, "", 403},
		{"invalid-checksum", original, hex, "AAAA", 400},
		{"unsigned", original, "UNSIGNED-PAYLOAD", sum, 200},
		{"unsigned-invalid-checksum", original, "UNSIGNED-PAYLOAD", "AAAA", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{"X-Amz-Content-Sha256": tc.payload}
			if tc.checksum != "" {
				headers["X-Amz-Checksum-Sha256"] = tc.checksum
			}
			req := bloodS3Request{method: "PUT", path: "/bucket/key", body: tc.body, headers: headers}
			resp, detail := bloodSignedRequest(t, fields, req)
			bloodCheck(t, resp.StatusCode == tc.status, "got %d: %s", resp.StatusCode, detail)
			if tc.status == 200 {
				bloodCheck(t, resp.Header.Get("X-Amz-Checksum-Sha256") == sum, "wrong checksum")
				headers["If-None-Match"] = "*"
				migrationRequest(t, fields, req, 412)
			}
			data, err := os.ReadFile(bloodBodyFile(dir, "key"))
			bloodMust(t, err, "installed bytes")
			bloodCheck(t, string(data) == original, "unexpected committed bytes")
			entries, err := os.ReadDir(filepath.Join(dir, ".stow-stages"))
			bloodMust(t, err, "published stages")
			bloodCheck(t, len(entries) == 0, "staging leaked: %v", entries)
		})
	}
	bloodSignalShutdown(t, process, syscall.SIGTERM)
	fields, _ = startTestBlood(t, nil, args...)
	_, got := bloodSignedRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/key"})
	bloodCheck(t, got == original, "reopened wrong bytes")
}

func TestBloodPartDigestAcrossCompetingCompletions(t *testing.T) {
	fields, _ := startTestBlood(t, nil, "serve", "--port=0", "--data-dir", t.TempDir(), "--max-bytes", "32")
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "bucket")
	start := func() string {
		u, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("object")})
		bloodMust(t, err, "start upload")
		return "/bucket/object?uploadId=" + *u.UploadId
	}
	first, second := start(), start()
	upload := func(path, number, body, digest string, want int) string {
		t.Helper()
		req := bloodS3Request{method: "PUT", path: path + "&partNumber=" + number, body: body, headers: map[string]string{"Content-MD5": digest}}
		resp, raw := migrationRequest(t, fields, req, want)
		if want != 200 {
			return raw
		}
		return "<Part><PartNumber>" + number + "</PartNumber><ETag>" + resp.Header.Get("ETag") + "</ETag></Part>"
	}
	const hello = "XUFAKrxLKna5cZ2REBfFkg=="
	const empty = "1B2M2Y8AsgTpgAmY7PhCfg=="
	two := upload(first, "2", "", empty, 200)
	one := upload(first, "1", "hello", hello, 200)
	upload(second, "1", "", empty, 200)
	migrationRequest(t, fields, bloodS3Request{method: "DELETE", path: second}, 204)
	upload(second, "1", "wrong", empty, 404)
	upload(first, "1", strings.Repeat("x", 33), empty, 507)
	bloodCheck(t, strings.Contains(upload(first, "0", "wrong", empty, 400), "InvalidArgument"), "invalid part must precede MD5")
	complete := func(parts string) bloodS3Request {
		return bloodS3Request{method: "POST", path: first, body: "<CompleteMultipartUpload>" + parts + "</CompleteMultipartUpload>"}
	}
	migrationRequest(t, fields, complete(two+one), 400)
	// Both finishers select only part one. The losing request must see a retired upload.
	gate := make(chan struct{})
	var wg sync.WaitGroup
	var results [2]int
	for i := range results {
		wg.Go(func() {
			<-gate
			resp, _ := bloodSignedRequest(t, fields, complete(one))
			results[i] = resp.StatusCode
		})
	}
	close(gate)
	wg.Wait()
	bloodCheck(t, results == [2]int{200, 404} || results == [2]int{404, 200}, "completion statuses %v", results)
	_, got := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/bucket/object"}, 200)
	bloodCheck(t, got == "hello", "wrong completed part: %q", got)
}
