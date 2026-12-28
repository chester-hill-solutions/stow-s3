package bloodapp

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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
