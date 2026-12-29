package bloodapp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
)

func bloodRefuseServe(t *testing.T, binary, want string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil || ctx.Err() != nil || !strings.Contains(stderr.String(), want) {
		t.Fatalf("serve %v: expected rejection %q, err=%v stderr=%s", args, want, err, stderr.String())
	}
}

func TestBloodServeNativeMultipartRetirement(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	dir := t.TempDir()
	args := []string{"serve", "--port", "0", "--data-dir", dir}
	ready, cmd := startTestBlood(t, nil, args...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "bucket")
	upload, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("pending")})
	bloodMust(t, err, "create upload")
	part := &s3.UploadPartInput{Bucket: upload.Bucket, Key: upload.Key, UploadId: upload.UploadId, PartNumber: aws.Int32(1)}
	for _, body := range []string{"first", ""} {
		part.Body = strings.NewReader(body)
		_, err = client.UploadPart(ctx, part)
		bloodMust(t, err, "replace part")
	}
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	staging := filepath.Join(dir, "parts", *upload.UploadId)
	path := filepath.Join(staging, "1.bin")
	data, err := os.ReadFile(path)
	bloodMust(t, err, "read empty replacement")
	bloodCheck(t, len(data) == 0, "old bytes survived replacement: %q", data)
	bloodMust(t, os.WriteFile(path, []byte("stale"), 0o600), "corrupt empty part")
	bloodRefuseServe(t, binary, "multipart", args...)
	bloodMust(t, os.Truncate(path, 0), "repair empty part")
	ready, cmd = startTestBlood(t, nil, append(args, "--max-bytes", "1")...)
	client = s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	_, err = client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: upload.Bucket, Key: upload.Key, UploadId: upload.UploadId})
	bloodMust(t, err, "abort reopened upload")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	_, err = os.Stat(staging)
	bloodCheck(t, os.IsNotExist(err), "abort left part directory: %v", err)
	bloodCheckRetiredOwnership(t, binary, dir, staging, args)
}

func bloodCheckRetiredOwnership(t *testing.T, binary, dir, retired string, args []string) {
	t.Helper()
	// A new directory with a retired ID is unrelated. The actual crash
	// between commit and unlink is covered by the SimDisk cut sweep.
	unknown := filepath.Join(dir, "parts", strings.Repeat("a", 32))
	for _, path := range []string{retired, unknown} {
		bloodMust(t, os.MkdirAll(path, 0o700), "create staging directory")
		bloodMust(t, os.WriteFile(filepath.Join(path, "1.bin"), []byte("keep"), 0o600), "add staged data")
	}
	bloodRefuseServe(t, binary, "multipart", args...)
	for _, path := range []string{retired, unknown} {
		data, err := os.ReadFile(filepath.Join(path, "1.bin"))
		bloodMust(t, err, "preserve staged data when recovery fails")
		bloodCheck(t, string(data) == "keep", "changed staged bytes for %s", path)
	}
	bloodMust(t, os.RemoveAll(unknown), "remove test fixture with unknown owner")
	bloodRefuseServe(t, binary, "multipart", args...)
	data, err := os.ReadFile(filepath.Join(retired, "1.bin"))
	bloodMust(t, err, "preserve recreated part")
	bloodCheck(t, string(data) == "keep", "swept a recreated upload")
	bloodMust(t, os.RemoveAll(retired), "remove unrelated test fixture")
	_, cmd := startTestBlood(t, nil, args...)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
}

func TestBloodNativePartPublication(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	dir := t.TempDir()
	args := []string{"serve", "--port=0", "--data-dir", dir}
	ready, cmd := startTestBlood(t, nil, args...)
	client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, "bucket")
	u, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("part")})
	bloodMust(t, err, "open upload")
	req := bloodS3Request{method: "PUT", path: "/bucket/part?partNumber=1&uploadId=" + *u.UploadId, body: "first"}
	resp, _ := bloodSignedRequest(t, ready, req)
	bloodCheck(t, resp.StatusCode == 200, "stage part: %s", resp.Status)
	etag := resp.Header.Get("ETag")
	restore := bloodBlockSnapshot(t, dir)
	req.body = "other"
	resp, _ = bloodSignedRequest(t, ready, req)
	bloodCheck(t, resp.StatusCode == 500, "blocked replacement: %s", resp.Status)
	restore()
	parts, err := client.ListParts(ctx, &s3.ListPartsInput{Bucket: u.Bucket, Key: u.Key, UploadId: u.UploadId})
	bloodMust(t, err, "list rolled-back part")
	bloodCheck(t, len(parts.Parts) == 1 && *parts.Parts[0].ETag == etag, "replacement leaked: %+v", parts.Parts)
	file := filepath.Join(dir, "parts", *u.UploadId, "1.bin")
	data, err := os.ReadFile(file)
	bloodMust(t, err, "read rolled-back part")
	bloodCheck(t, string(data) == "first", "wrong part survived: %q", data)
	staged := fmt.Sprintf("%s.next-%x", file, sha256.Sum256(data))
	bloodMust(t, os.Rename(file, staged), "interrupt publication")
	bloodMust(t, os.WriteFile(file, []byte("older"), 0600), "restore previous part")
	// A second opener must acquire the directory lock before any recovery.
	other, err := blood.NewFilesystemStore(dir)
	if err == nil {
		_ = other.Close()
		t.Fatal("Go adapter opened an active store")
	}
	_, err = os.Stat(staged)
	bloodMust(t, err, "second opener replayed publication without the lock")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	bloodCheckPartRecoveryGuards(t, dir, file, staged)
	store, err := blood.NewFilesystemStore(dir)
	bloodMust(t, err, "recover staged bytes via the Go binding")
	defer store.Close()
	multi, ok := storage.Store(store).(storage.MultipartStore)
	bloodCheck(t, ok, "Go binding does not support multipart uploads")
	stored, err := multi.ListParts(ctx, *u.UploadId)
	bloodMust(t, err, "list recovered parts")
	_, err = multi.CompleteMultipartUpload(ctx, *u.UploadId, stored)
	bloodMust(t, err, "complete recovered upload")
	bloodMust(t, store.Close(), "close recovered store")
	ready, _ = startTestBlood(t, nil, args...)
	resp, got := bloodSignedRequest(t, ready, bloodS3Request{method: "GET", path: "/bucket/part"})
	bloodCheck(t, resp.StatusCode == 200 && got == "first", "recovered %s %q", resp.Status, got)
}

func bloodCheckPartRecoveryGuards(t *testing.T, dir, file, staged string) {
	t.Helper()
	binary := os.Getenv("STOW_BLOOD_APP")
	args := []string{"serve", "--port=0", "--data-dir", dir}
	owner := filepath.Dir(file)
	bloodMust(t, os.Rename(owner, owner+".old"), "move owner directory")
	bloodMust(t, os.Symlink(owner+".old", owner), "link owner directory")
	bloodRefuseServe(t, binary, "multipart", args...)
	bloodMust(t, os.Remove(owner), "unlink owner directory")
	bloodMust(t, os.Rename(owner+".old", owner), "restore owner directory")
	state := filepath.Join(dir, "state.json")
	snapshot, err := os.ReadFile(state)
	bloodMust(t, err, "read part descriptor")
	bad := strings.Replace(string(snapshot), `"bucket":"bucket"`, `"bucket":"wrong"`, 1)
	bloodCheck(t, bad != string(snapshot), "missing upload bucket")
	bloodMust(t, os.WriteFile(state, []byte(bad), 0600), "damage owner binding")
	bloodRefuseServe(t, binary, "multipart", args...)
	bloodMust(t, os.WriteFile(state, snapshot, 0600), "repair owner binding")
	before, err := os.ReadFile(file)
	bloodMust(t, err, "read uncommitted destination")
	bloodCheck(t, string(before) == "older", "recovery published under invalid ownership: %q", before)
	bloodMust(t, os.Rename(staged, staged+".original"), "save owner of interrupted stage")
	bloodMust(t, os.WriteFile(staged, []byte("wrong"), 0600), "corrupt stage")
	bloodRefuseServe(t, binary, "multipart", args...)
	bloodMust(t, os.Remove(staged), "remove corrupt stage")
	bloodRefuseServe(t, binary, "multipart", args...)
	bloodMust(t, os.Rename(staged+".original", staged), "repair stage")
	// A valid stage is still no authority to overwrite an unknown predecessor.
	bloodRefuseServe(t, binary, "multipart", args...)
	after, err := os.ReadFile(file)
	bloodMust(t, err, "preserve ambiguous predecessor")
	bloodCheck(t, string(after) == "older", "clobbered unowned part: %q", after)
	bloodMust(t, os.Remove(file), "operator removes injected predecessor")
}

func bloodBlockSnapshot(t *testing.T, dir string) func() {
	t.Helper()
	path := filepath.Join(dir, "state.json")
	bloodMust(t, os.Rename(path, path+".saved"), "save snapshot")
	bloodMust(t, os.Mkdir(path, 0700), "block local publication")
	return func() {
		t.Helper()
		bloodMust(t, os.Remove(path), "unblock publication")
		bloodMust(t, os.Rename(path+".saved", path), "restore snapshot")
	}
}

func TestBloodNativeRefusesInvalidBody(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	dir := t.TempDir()
	bloodGoLocalStoreObject(t, dir)
	ready, _ := startTestBlood(t, nil, "serve", "--port=0", "--data-dir", dir)
	root := filepath.Join(dir, "bodies")
	files, err := os.ReadDir(root)
	bloodMust(t, err, "find stored body")
	bloodCheck(t, len(files) == 1, "unexpected files: %v", files)
	path := filepath.Join(root, files[0].Name())
	check := func() {
		t.Helper()
		for _, headers := range []map[string]string{nil, {"Range": "bytes=1-3"}} {
			resp, text := bloodSignedRequest(t, ready, bloodS3Request{method: "GET", path: "/bucket/key", headers: headers})
			bloodCheck(t, resp.StatusCode == 500 && strings.Contains(text, "InternalError"), "invalid body served: %s %q", resp.Status, text)
		}
	}
	bloodMust(t, os.WriteFile(path, []byte("oversized"), 0600), "enlarge stored body")
	check()
	bloodMust(t, os.WriteFile(path, []byte("go-local"), 0600), "repair length")
	bloodMust(t, os.Rename(path, path+".old"), "move body")
	bloodMust(t, os.Symlink(path+".old", path), "link body")
	check()
	bloodMust(t, os.Remove(path), "unlink body")
	bloodMust(t, os.Rename(path+".old", path), "restore body")
	bloodMust(t, os.Rename(root, root+".old"), "move body directory")
	bloodMust(t, os.Symlink(root+".old", root), "link body directory")
	check()
}
