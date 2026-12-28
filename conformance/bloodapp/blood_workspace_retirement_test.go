package bloodapp

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
)

type completionFixture struct {
	key    string
	chunks []string
}

func TestBloodWorkspaceServeInterruptedCompletion(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	for _, tc := range []completionFixture{
		{key: "completed.txt", chunks: []string{"data"}},
		{key: "docs/NUL.txt", chunks: []string{"data"}},
		{key: "multi.txt", chunks: []string{strings.Repeat("x", storage.MinPartSize), "tail"}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			f := prepareBloodWorkspaceServe(t, binary)
			// Four seed bytes leave room for the staging parts or the finished object.
			rewriteBloodWorkspaceRecord(t, f.registry, f.workspace, func(record map[string]any) {
				record["max_bytes"] = 4 + len(strings.Join(tc.chunks, ""))
				record["max_multipart_uploads"] = 1
			})
			upload := interruptWorkspaceCompletion(t, binary, f, tc)
			verifyWorkspaceRetirement(t, binary, f, tc, upload)
		})
	}
}

func interruptWorkspaceCompletion(t *testing.T, binary string, f bloodWorkspaceServeFixture, tc completionFixture) string {
	t.Helper()
	key := tc.key
	ready, cmd := startBloodWorkspaceServe(t, binary, f)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	ctx := t.Context()
	input := &s3.CreateMultipartUploadInput{Bucket: &f.bucket, Key: &key, Metadata: map[string]string{"origin": "complete"}}
	upload, err := client.CreateMultipartUpload(ctx, input)
	bloodMust(t, err, "start completion fixture")
	parts := make([]types.CompletedPart, 0, len(tc.chunks))
	for i, chunk := range tc.chunks {
		number := aws.Int32(int32(i + 1))
		part, err := client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: &f.bucket, Key: &key, UploadId: upload.UploadId, PartNumber: number, Body: strings.NewReader(chunk),
		})
		bloodMust(t, err, "stage bytes up to quota")
		parts = append(parts, types.CompletedPart{PartNumber: number, ETag: part.ETag})
	}
	stop := filepath.Join(f.root, ".stow", "finished-"+*upload.UploadId)
	bloodMust(t, os.WriteFile(stop, []byte("other"), 0o600), "block retirement")
	_, err = client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &f.bucket, Key: &key, UploadId: upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InternalError", "late retirement failure: %v", err)
	if _, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: &f.bucket}, func(o *s3.Options) {
		o.RetryMaxAttempts = 1
	}); err == nil || bloodAPIErrorCode(t, err) != "InternalError" {
		t.Fatalf("exposed incomplete multipart state: %v", err)
	}
	bloodKillProcess(t, cmd)
	for range 2 {
		bloodRefuseWorkspaceServe(t, binary, f, "incomplete multipart publication")
	}
	if s, err := workspace.New(workspace.Options{Root: f.root, Bucket: f.bucket}); err == nil {
		_ = s.Close()
		t.Fatal("Go reopened a pending native publication")
	}
	other, err := os.ReadFile(stop)
	bloodMust(t, err, "read colliding file")
	bloodCheck(t, string(other) == "other", "overwrote colliding file")
	bloodMust(t, os.Remove(stop), "allow recovery")
	return *upload.UploadId
}

func verifyWorkspaceRetirement(t *testing.T, binary string, f bloodWorkspaceServeFixture, tc completionFixture, id string) {
	t.Helper()
	key, want := tc.key, strings.Join(tc.chunks, "")
	var tags []string
	for _, chunk := range tc.chunks {
		tags = append(tags, storage.ETagForBytes([]byte(chunk)))
	}
	etag := storage.CompletionETag(tags)
	for range 2 {
		ready, cmd := startBloodWorkspaceServe(t, binary, f)
		_, client := bloodWorkspaceClientFromReady(t, ready)
		ctx := t.Context()
		head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &f.bucket, Key: &key})
		bloodMust(t, err, "read completed object")
		bloodCheck(t, aws.ToInt64(head.ContentLength) == int64(len(want)) && aws.ToString(head.ETag) == etag && head.Metadata["origin"] == "complete", "lost published object: %+v", head)
		list, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: &f.bucket})
		bloodMust(t, err, "check committed owner retirement")
		bloodCheck(t, len(list.Uploads) == 0, "charged an already completed upload")
		_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: &f.bucket, Key: aws.String("overflow"), Body: strings.NewReader("x")})
		bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "lost completed object usage: %v", err)
		bloodKillProcess(t, cmd)
	}
	for _, rel := range []string{".multipart-completion", "multipart/" + id, "finished-" + id} {
		_, err := os.Lstat(filepath.Join(f.root, ".stow", rel))
		bloodCheck(t, os.IsNotExist(err), "retained staging %s: %v", rel, err)
	}
	store, err := workspace.New(workspace.Options{Root: f.root, Bucket: f.bucket})
	bloodMust(t, err, "open recovered object in Go")
	defer store.Close()
	body, meta, err := store.GetObject(t.Context(), f.bucket, key)
	bloodMust(t, err, "read recovered object in Go")
	data, err := io.ReadAll(body)
	bloodMust(t, err, "read multipart bytes")
	bloodMust(t, body.Close(), "close multipart bytes")
	bloodCheck(t, string(data) == want && meta.Metadata["origin"] == "complete" && meta.ETag == etag, "lost multipart identity: %d bytes %+v", len(data), meta)
}

func TestBloodWorkspaceServeRefusedAbort(t *testing.T) {
	binary := migrationCandidate(t)
	f := prepareBloodWorkspaceServe(t, binary)
	ready, cmd := startBloodWorkspaceServe(t, binary, f)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	input := &s3.CreateMultipartUploadInput{Bucket: &f.bucket, Key: aws.String("reserved")}
	upload, err := client.CreateMultipartUpload(t.Context(), input)
	bloodMust(t, err, "reserve upload")
	stop := filepath.Join(f.root, ".stow", "finished-"+*upload.UploadId)
	bloodMust(t, os.WriteFile(stop, []byte("other"), 0600), "block abort")
	abort := &s3.AbortMultipartUploadInput{Bucket: input.Bucket, Key: input.Key, UploadId: upload.UploadId}
	_, err = client.AbortMultipartUpload(t.Context(), abort, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InternalError" && strings.Contains(err.Error(), "Could not access multipart upload state"), "reported abort as committed: %v", err)
	bloodKillProcess(t, cmd)
	ready, cmd = startBloodWorkspaceServe(t, binary, f)
	_, client = bloodWorkspaceClientFromReady(t, ready)
	list, err := client.ListMultipartUploads(t.Context(), &s3.ListMultipartUploadsInput{Bucket: &f.bucket})
	bloodMust(t, err, "read preserved upload")
	bloodCheck(t, len(list.Uploads) == 1 && aws.ToString(list.Uploads[0].UploadId) == *upload.UploadId, "lost upload after refused abort")
	original, err := os.ReadFile(stop)
	bloodMust(t, err, "read collision")
	bloodCheck(t, string(original) == "other", "abort removed foreign bytes")
	bloodMust(t, os.Remove(stop), "allow retry")
	_, err = client.AbortMultipartUpload(t.Context(), abort)
	bloodMust(t, err, "retry interrupted abort")
	bloodKillProcess(t, cmd)
}
