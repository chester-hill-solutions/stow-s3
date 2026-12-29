package bloodapp

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
)

// Each request prepares a distinct body. A competing commit can consume the
// last byte of quota or create the target before this request publishes.
func TestBloodNativeConcurrentConditionalPut(t *testing.T) {
	if os.Getenv("STOW_BLOOD_APP") == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, tc := range []struct {
		name, refusal string
		distinctKeys  bool
	}{
		{name: "same-key", refusal: "PreconditionFailed"},
		{name: "different-keys", refusal: "InsufficientStorage", distinctKeys: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const size = 1 << 20
			fields, _ := startTestBlood(t, nil, "serve", "--memory", "--port", "0", "--max-bytes", fmt.Sprint(size))
			client := s3TestClient(fields["endpoint"], fields["access_key"], fields["secret_key"])
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			bloodClientCreateBucket(t, ctx, client, "bucket")
			var writes [4]struct {
				key, body string
				out       *s3.PutObjectOutput
				err       error
			}
			var ready, done sync.WaitGroup
			ready.Add(len(writes))
			start := make(chan struct{})
			for i := range writes {
				w := &writes[i]
				w.key = "contended"
				if tc.distinctKeys {
					w.key = fmt.Sprintf("key-%d", i)
				}
				w.body = strings.Repeat(string(rune('A'+i)), size)
				done.Go(func() {
					ready.Done()
					<-start
					w.out, w.err = client.PutObject(ctx, &s3.PutObjectInput{
						Bucket: aws.String("bucket"), Key: &w.key, Body: strings.NewReader(w.body), IfNoneMatch: aws.String("*"),
					}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
				})
			}
			ready.Wait()
			close(start)
			done.Wait()

			winner := -1
			for i, w := range writes {
				if w.err != nil {
					bloodCheck(t, bloodAPIErrorCode(t, w.err) == tc.refusal, "PUT %d: %v", i, w.err)
					continue
				}
				bloodCheck(t, winner < 0, "PUTs %d and %d both succeeded", winner, i)
				winner = i
			}
			bloodCheck(t, winner >= 0, "all PUTs failed")
			w := writes[winner]
			etag := storage.ETagForBytes([]byte(w.body))
			bloodCheck(t, aws.ToString(w.out.ETag) == etag, "PUT %d returned the wrong ETag", winner)
			list, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String("bucket")})
			bloodMust(t, err, "list committed objects")
			bloodCheck(t, len(list.Contents) == 1, "listed %d committed objects, want 1", len(list.Contents))
			obj := list.Contents[0]
			bloodCheck(t, aws.ToString(obj.Key) == w.key && aws.ToString(obj.ETag) == etag, "list differs from PUT %d", winner)
			bloodCheck(t, bloodClientBody(t, ctx, client, "bucket", w.key) == w.body, "stored body differs from PUT %d", winner)
		})
	}
}

// A missing target costs one object slot regardless of the number of uploads.
// Each upload still consumes an independent upload slot and its own staged bytes.
func TestBloodServeMultipartReservations(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	limits := []string{"--max-objects", "2", "--max-bytes", "8"}
	t.Run("workspace", func(t *testing.T) {
		fixture := prepareBloodWorkspaceServe(t, binary)
		ready, cmd := startBloodWorkspaceServe(t, binary, fixture, limits...)
		_, client := bloodWorkspaceClientFromReady(t, ready)
		upload := bloodReserveMultipart(t, client, fixture.bucket)
		bloodSignalShutdown(t, cmd, syscall.SIGTERM)
		bloodRefuseWorkspaceServe(t, binary, fixture, "quota", "--max-objects", "1")
		ready, _ = startBloodWorkspaceServe(t, binary, fixture, limits...)
		_, client = bloodWorkspaceClientFromReady(t, ready)
		bloodFinishReserved(t, client, upload)
	})
	t.Run("native", func(t *testing.T) {
		args := []string{"serve", "--data-dir", t.TempDir(), "--port", "0"}
		ready, cmd := startTestBlood(t, nil, append(args, limits...)...)
		client := s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
		bloodClientCreateBucket(t, t.Context(), client, "seed-bucket")
		bloodClientCreateBucket(t, t.Context(), client, "another-bucket")
		_, err := client.PutObject(t.Context(), &s3.PutObjectInput{Bucket: aws.String("seed-bucket"), Key: aws.String("seed.txt"), Body: strings.NewReader("seed")})
		bloodMust(t, err, "put in a different bucket")
		upload := bloodReserveMultipart(t, client, "another-bucket")
		bloodSignalShutdown(t, cmd, syscall.SIGTERM)
		bloodRefuseServe(t, binary, "quota", append(args, "--max-objects", "1")...)
		bloodRefuseServe(t, binary, "quota", append(args, "--max-bytes", "7")...)
		ready, _ = startTestBlood(t, nil, append(args, limits...)...)
		client = s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
		bloodFinishReserved(t, client, upload)
	})
}

func bloodReserveMultipart(t *testing.T, client *s3.Client, bucket string) *s3.CompleteMultipartUploadInput {
	t.Helper()
	ctx := t.Context()
	target := &s3.CreateMultipartUploadInput{Bucket: &bucket, Key: aws.String("target")}
	first, err := client.CreateMultipartUpload(ctx, target)
	bloodMust(t, err, "reserve object")
	second, err := client.CreateMultipartUpload(ctx, target)
	bloodMust(t, err, "share object reservation")
	_, err = client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &bucket, Key: aws.String("other")})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "different target admitted: %v", err)
	_, err = client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: &bucket, Key: target.Key, UploadId: first.UploadId})
	bloodMust(t, err, "release just one upload")
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: &bucket, Key: aws.String("other"), Body: strings.NewReader("")})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "PUT took reserved slot: %v", err)
	part := &s3.UploadPartInput{Bucket: &bucket, Key: target.Key, UploadId: second.UploadId, PartNumber: aws.Int32(1)}
	part.Body = strings.NewReader("part")
	_, err = client.UploadPart(ctx, part)
	bloodMust(t, err, "fill byte limit")
	part.Body = strings.NewReader("next")
	latest, err := client.UploadPart(ctx, part)
	bloodMust(t, err, "replace within byte limit")
	part.Body = strings.NewReader("larger")
	_, err = client.UploadPart(ctx, part)
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "accepted over-quota replacement: %v", err)
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: &bucket, Key: target.Key, Body: strings.NewReader("X")})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "ignored staged bytes: %v", err)
	return &s3.CompleteMultipartUploadInput{
		Bucket: &bucket, Key: target.Key, UploadId: second.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{PartNumber: part.PartNumber, ETag: latest.ETag}}},
	}
}

func bloodFinishReserved(t *testing.T, client *s3.Client, upload *s3.CompleteMultipartUploadInput) {
	t.Helper()
	ctx := t.Context()
	_, err := client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: upload.Bucket, Key: aws.String("wrong"), UploadId: upload.UploadId})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "NoSuchUpload", "wrong-key abort: %v", err)
	_, err = client.CompleteMultipartUpload(ctx, upload)
	bloodMust(t, err, "convert reservation to committed object")
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: upload.Bucket, Key: upload.Key})
	bloodMust(t, err, "head completed object")
	bloodCheck(t, aws.ToInt64(head.ContentLength) == 4, "incorrect completed size: %v", head.ContentLength)
	_, err = client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: upload.Bucket, Key: upload.Key})
	bloodMust(t, err, "existing object needs no reservation")
	_, err = client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: upload.Bucket, Key: upload.Key})
	bloodMust(t, err, "delete with pending upload")
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: upload.Bucket, Key: aws.String("other"), Body: strings.NewReader("x")})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "deletion lost reservation: %v", err)
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: upload.Bucket, Key: upload.Key, Body: strings.NewReader("y")})
	bloodMust(t, err, "put at reserved target")
}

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

func TestBloodServeNativeMultipartRecovery(t *testing.T) {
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
	input := &s3.CreateMultipartUploadInput{Bucket: aws.String("bucket"), Key: aws.String("pending")}
	upload, err := client.CreateMultipartUpload(ctx, input)
	bloodMust(t, err, "initiate")
	put := &s3.UploadPartInput{Bucket: input.Bucket, Key: input.Key, UploadId: upload.UploadId, PartNumber: aws.Int32(1), Body: strings.NewReader("saved")}
	part, err := client.UploadPart(ctx, put)
	bloodMust(t, err, "stage native part")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	stateFile := filepath.Join(dir, "state.json")
	state, err := os.ReadFile(stateFile)
	bloodMust(t, err, "read descriptors")
	bloodMust(t, os.Remove(stateFile), "remove descriptors")
	bloodRefuseServe(t, binary, "state", args...)
	_, err = os.Stat(stateFile)
	bloodCheck(t, os.IsNotExist(err), "missing descriptors replaced: %v", err)
	bad := strings.ReplaceAll(string(state), *upload.UploadId, "bad-id")
	bloodCheck(t, bad != string(state), "upload ID missing from descriptors")
	bloodMust(t, os.WriteFile(stateFile, []byte(bad), 0o600), "damage owner")
	bloodRefuseServe(t, binary, "multipart", args...)
	bloodMust(t, os.WriteFile(stateFile, state, 0o600), "restore owner")
	partPath := filepath.Join(dir, "parts", *upload.UploadId, "1.bin")
	data, err := os.ReadFile(partPath)
	bloodMust(t, err, "retained part")
	bloodCheck(t, string(data) == "saved", "changed part: %q", data)
	bloodMust(t, os.WriteFile(partPath, data[:2], 0o600), "truncate part")
	bloodRefuseServe(t, binary, "multipart", args...)
	bloodMust(t, os.WriteFile(partPath, data, 0o600), "repair part")
	ready, _ = startTestBlood(t, nil, args...)
	client = s3TestClient(ready["endpoint"], ready["access_key"], ready["secret_key"])
	_, err = client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: input.Bucket, Key: input.Key, UploadId: upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{PartNumber: put.PartNumber, ETag: part.ETag}}},
	})
	bloodMust(t, err, "complete repaired native upload")
	_, err = os.Stat(partPath)
	bloodCheck(t, os.IsNotExist(err), "completed native upload left staged bytes: %v", err)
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
