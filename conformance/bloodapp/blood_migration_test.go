package bloodapp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// The release workflow supplies verified, unpacked binaries. Keep the fixtures
// private, offline, and independent of whichever backend this test links.
type migrationBinaries struct {
	previous, rc4, candidate string
}

func releaseBinaries(t *testing.T) migrationBinaries {
	t.Helper()
	b := migrationBinaries{os.Getenv("STOW_BLOOD_LEGACY_APP"), os.Getenv("STOW_BLOOD_RC4_APP"), os.Getenv("STOW_BLOOD_APP")}
	if b.previous == "" && b.rc4 == "" {
		t.Skip("requires the packed 0.4.4 and RC4 executables")
	}
	t.Setenv("HOME", t.TempDir())
	bloodCheck(t, b.candidate != "", "missing STOW_BLOOD_APP")
	for version, binary := range map[string]string{"0.4.4": b.previous, "0.5.0-rc.4": b.rc4} {
		cmd := exec.CommandContext(t.Context(), binary, "--version")
		cmd.Env = envWithout("STOW_")
		out, err := cmd.Output()
		bloodMust(t, err, "check "+version)
		bloodCheck(t, strings.TrimSpace(string(out)) == "stow-s3 "+version, "unexpected version: %s", out)
	}
	return b
}

func migrationServer(t *testing.T, binary, dir string) (map[string]string, *exec.Cmd) {
	t.Helper()
	return startTestBinary(t, binary, nil, "serve", "--host", "127.0.0.1", "--port", "0", "--data-dir", dir,
		"--access-key", "migration-test", "--secret-key", "synthetic-only")
}

func migrationSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries := make(map[string]string)
	// Walk OS paths directly: io/fs rejects the invalid UTF-8 names under test.
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var data []byte
		if info.Mode().IsRegular() {
			data, err = os.ReadFile(path)
		}
		name, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		entries[filepath.ToSlash(name)] = fmt.Sprintf("%v %x", info.Mode(), sha256.Sum256(data))
		return err
	})
	bloodMust(t, err, "snapshot "+dir)
	return entries
}

func migrationCopy(t *testing.T, dir, name string) string {
	t.Helper()
	dst := filepath.Join(filepath.Dir(dir), name)
	bloodMust(t, os.CopyFS(dst, os.DirFS(dir)), "isolate "+name)
	return dst
}

func migrateStore(t *testing.T, binary, src, dst, refusal string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "migrate", "--from", src, "--to", dst)
	cmd.Env = envWithout("STOW_")
	out, err := cmd.CombinedOutput()
	bloodMust(t, ctx.Err(), "migration timed out")
	if refusal != "" {
		bloodCheck(t, err != nil && strings.Contains(string(out), refusal), "want refusal %q: %v %s", refusal, err, out)
		return string(out)
	}
	bloodCheck(t, err == nil && strings.Contains(string(out), "Migrated"), "migration: %v %s", err, out)
	return string(out)
}

const migrationPath = "/qualification/nested/payload.bin"

func migrationRequest(t *testing.T, fields map[string]string, request bloodS3Request, want int) (*http.Response, string) {
	t.Helper()
	resp, body := bloodSignedRequest(t, fields, request)
	bloodCheck(t, resp.StatusCode == want, "%s %s: got %d, want %d: %.256q", request.method, request.path, resp.StatusCode, want, body)
	return resp, body
}

type migratedFixture struct {
	body, checksum, etag, modified string
	pending                        *s3.CompleteMultipartUploadInput
}

func writeMigrationFixture(t *testing.T, fields map[string]string) migratedFixture {
	t.Helper()
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/qualification"}, 200)
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/empty-bucket"}, 200)
	data := strings.Repeat("\x00\xffrelease-044\n", 610)
	digest := sha256.Sum256([]byte(data))
	checksum := base64.StdEncoding.EncodeToString(digest[:])
	headers := map[string]string{"Content-Type": "application/x-stow", "X-Amz-Meta-Provenance": "release-044", "X-Amz-Checksum-Sha256": checksum}
	put, _ := migrationRequest(t, fields, bloodS3Request{method: "PUT", path: migrationPath, body: data, headers: headers}, 200)
	head, _ := migrationRequest(t, fields, bloodS3Request{method: "HEAD", path: migrationPath}, 200)
	for _, n := range []int{0, 129, 1024} {
		migrationRequest(t, fields, bloodS3Request{method: "PUT", path: migrationKey(n), body: strings.Repeat("z", n)}, 200)
	}
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	newUpload := &s3.CreateMultipartUploadInput{Bucket: aws.String("qualification"), Key: aws.String("pending"), ContentType: aws.String("text/plain"), Metadata: map[string]string{"stage": "before"}}
	upload, err := client.CreateMultipartUpload(t.Context(), newUpload)
	bloodMust(t, err, "initiate on 0.4.4")
	part := &s3.UploadPartInput{Bucket: newUpload.Bucket, Key: newUpload.Key, UploadId: upload.UploadId, PartNumber: aws.Int32(1), Body: strings.NewReader("part")}
	staged, err := client.UploadPart(t.Context(), part)
	bloodMust(t, err, "stage on 0.4.4")
	return migratedFixture{body: data, checksum: checksum, etag: put.Header.Get("ETag"), modified: head.Header.Get("Last-Modified"), pending: &s3.CompleteMultipartUploadInput{
		Bucket: newUpload.Bucket, Key: newUpload.Key, UploadId: upload.UploadId, MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{PartNumber: part.PartNumber, ETag: staged.ETag}}},
	}}
}

func migrationKey(n int) string {
	if n == 0 {
		return "/qualification/empty"
	}
	return "/qualification/" + strings.Repeat("k", n)
}

func checkMigrationFixture(t *testing.T, fields map[string]string, f migratedFixture) {
	t.Helper()
	head, _ := migrationRequest(t, fields, bloodS3Request{method: "HEAD", path: migrationPath, headers: map[string]string{"X-Amz-Checksum-Mode": "ENABLED"}}, 200)
	for k, v := range map[string]string{"ETag": f.etag, "Last-Modified": f.modified, "Content-Type": "application/x-stow", "X-Amz-Meta-Provenance": "release-044", "X-Amz-Checksum-Sha256": f.checksum} {
		bloodCheck(t, v != "" && head.Header.Get(k) == v, "HEAD %s=%q want %q", k, head.Header.Get(k), v)
	}
	_, body := migrationRequest(t, fields, bloodS3Request{method: "GET", path: migrationPath, headers: map[string]string{"If-Match": f.etag}}, 200)
	bloodCheck(t, body == f.body, "changed bytes")
	migrationRequest(t, fields, bloodS3Request{method: "GET", path: migrationPath, headers: map[string]string{"If-None-Match": f.etag}}, 304)
	migrationRequest(t, fields, bloodS3Request{method: "GET", path: migrationPath, headers: map[string]string{"If-Match": `"unrelated"`}}, 412)
	resp, part := migrationRequest(t, fields, bloodS3Request{method: "GET", path: migrationPath, headers: map[string]string{"Range": "bytes=17-58"}}, 206)
	bloodCheck(t, part == f.body[17:59] && resp.Header.Get("Content-Range") == fmt.Sprintf("bytes 17-58/%d", len(f.body)), "invalid range")
	migrationRequest(t, fields, bloodS3Request{method: "HEAD", path: "/empty-bucket"}, 200)
	_, list := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/qualification?list-type=2&prefix=nested%2F"}, 200)
	bloodCheck(t, strings.Contains(list, "<Key>nested/payload.bin</Key>") && strings.Contains(list, "<KeyCount>1</KeyCount>"), "wrong listing: %s", list)
	for _, n := range []int{0, 129, 1024} {
		_, data := migrationRequest(t, fields, bloodS3Request{method: "GET", path: migrationKey(n)}, 200)
		bloodCheck(t, data == strings.Repeat("z", n), "key length %d changed", n)
	}
}

func checkMigratedPart(t *testing.T, fields map[string]string, f migratedFixture, complete bool) {
	t.Helper()
	client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
	p := f.pending
	list, err := client.ListParts(t.Context(), &s3.ListPartsInput{Bucket: p.Bucket, Key: p.Key, UploadId: p.UploadId})
	bloodMust(t, err, "list reserved parts")
	bloodCheck(t, len(list.Parts) == 1 && aws.ToString(list.Parts[0].ETag) == aws.ToString(p.MultipartUpload.Parts[0].ETag) && aws.ToInt64(list.Parts[0].Size) == 4, "part changed: %v", list.Parts)
	if complete {
		_, err = client.CompleteMultipartUpload(t.Context(), p)
		bloodMust(t, err, "complete migrated upload")
	}
}

func TestBloodReleasedStoreMigration(t *testing.T) {
	b := releaseBinaries(t)
	original := filepath.Join(t.TempDir(), "original")
	fields, cmd := migrationServer(t, b.previous, original)
	f := writeMigrationFixture(t, fields)
	checkMigrationFixture(t, fields, f)
	checkMigratedPart(t, fields, f, false)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	originalState := migrationSnapshot(t, original)
	from := migrationCopy(t, original, "copy")
	before := migrationSnapshot(t, from)
	to := filepath.Join(filepath.Dir(original), "destination")
	bloodRefuseServe(t, b.rc4, "missing state.json", "serve", "--port", "0", "--data-dir", from)
	bloodRefuseServe(t, b.candidate, "migrate", "serve", "--port", "0", "--data-dir", from)
	migrateStore(t, b.candidate, from, to, "")
	bloodCheck(t, maps.Equal(before, migrationSnapshot(t, from)), "migration modified its source")
	published := migrationSnapshot(t, to)
	migrateStore(t, b.candidate, from, to, "destination")
	bloodRefuseServe(t, b.previous, "buckets", "serve", "--port", "0", "--data-dir", to)
	bloodCheck(t, maps.Equal(published, migrationSnapshot(t, to)), "retry or downgrade altered destination")
	fields, cmd = migrationServer(t, b.candidate, to)
	checkMigrationFixture(t, fields, f)
	checkMigratedPart(t, fields, f, true)
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/qualification/after", body: "new write"}, 200)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	fields, cmd = migrationServer(t, b.candidate, to)
	checkMigrationFixture(t, fields, f)
	got, data := migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/qualification/pending"}, 200)
	bloodCheck(t, data == "part" && got.Header.Get("X-Amz-Meta-Stage") == "before" && got.Header.Get("Content-Type") == "text/plain", "completion lost data: %q %v", data, got.Header)
	_, data = migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/qualification/after"}, 200)
	bloodCheck(t, data == "new write", "post-migration write missing")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	fields, cmd = migrationServer(t, b.previous, migrationCopy(t, original, "rollback"))
	checkMigrationFixture(t, fields, f)
	checkMigratedPart(t, fields, f, false)
	migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/qualification/after"}, 404)
	migrationRequest(t, fields, bloodS3Request{method: "GET", path: "/qualification/pending"}, 404)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	bloodCheck(t, maps.Equal(originalState, migrationSnapshot(t, original)), "original store changed")
}

func TestBloodReleasedDowngradeGuard(t *testing.T) {
	b := releaseBinaries(t)
	dir := filepath.Join(t.TempDir(), "rc4")
	fields, cmd := migrationServer(t, b.rc4, dir)
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: "/qualification"}, 200)
	migrationRequest(t, fields, bloodS3Request{method: "PUT", path: migrationPath, body: "rc4"}, 200)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	mixed := migrationCopy(t, dir, "mixed")
	fields, cmd = migrationServer(t, b.previous, mixed)
	migrationRequest(t, fields, bloodS3Request{method: "GET", path: migrationPath}, 404)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	before := migrationSnapshot(t, mixed)
	bloodRefuseServe(t, b.candidate, "mixed", "serve", "--data-dir", mixed, "--port", "0")
	migrateStore(t, b.candidate, mixed, filepath.Join(filepath.Dir(dir), "bad"), "mixed")
	bloodCheck(t, maps.Equal(before, migrationSnapshot(t, mixed)), "mixed store changed")
	fields, cmd = migrationServer(t, b.candidate, dir)
	_, data := migrationRequest(t, fields, bloodS3Request{method: "GET", path: migrationPath}, 200)
	bloodCheck(t, data == "rc4", "RC4 data changed")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	bloodRefuseServe(t, b.previous, "buckets", "serve", "--port", "0", "--data-dir", dir)
}
