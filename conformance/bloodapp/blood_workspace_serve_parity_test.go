package bloodapp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

func bloodWorkspaceClientFromReady(t *testing.T, ready map[string]any) (string, *s3.Client) {
	t.Helper()
	endpoint, _ := ready["endpoint"].(string)
	access, _ := ready["access_key_id"].(string)
	secret, _ := ready["secret_access_key"].(string)
	if endpoint == "" || access == "" || secret == "" {
		t.Fatalf("incomplete readiness: %+v", ready)
	}
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider(access, secret, "")}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true
	})
	return endpoint, client
}

func bloodAPIErrorCode(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("expected an API error")
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("not an API error: %v", err)
	}
	return apiErr.ErrorCode()
}

func TestBloodWorkspaceServeCopyConditionalsChecksumsAndBatchDelete(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	bloodWorkspaceCheckCopy(t, ctx, client, fixture)
	bloodWorkspaceCheckConditionalsAndChecksums(t, ctx, client, fixture)
	bloodWorkspaceCheckBatchDelete(t, ctx, client, fixture)
}

func bloodWorkspaceCheckCopy(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	sourcePut, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("source.txt"), Body: strings.NewReader("copy me"),
		ContentType: aws.String("text/plain"), Metadata: map[string]string{"owner": "blood"},
	})
	bloodMust(t, err, "put copy source")
	headerChecked, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("source.txt")})
	bloodMust(t, err, "head source")
	if headerChecked.Metadata["owner"] != "blood" || aws.ToString(headerChecked.ContentType) != "text/plain" {
		t.Fatalf("source metadata=%v ct=%q", headerChecked.Metadata, aws.ToString(headerChecked.ContentType))
	}
	_, err = client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("copied.txt"),
		CopySource: aws.String(fixture.bucket + "/source.txt"),
	})
	bloodMust(t, err, "copy object")
	if body, err := os.ReadFile(filepath.Join(fixture.root, "copied.txt")); err != nil || string(body) != "copy me" {
		t.Fatalf("copied disk body=%q err=%v", body, err)
	}
	copiedHead, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("copied.txt")})
	bloodMust(t, err, "head copied")
	if copiedHead.Metadata["owner"] != "blood" || aws.ToString(copiedHead.ContentType) != "text/plain" || aws.ToString(copiedHead.ETag) != aws.ToString(sourcePut.ETag) {
		t.Fatalf("copied metadata=%v ct=%q etag=%q want %q", copiedHead.Metadata, aws.ToString(copiedHead.ContentType), aws.ToString(copiedHead.ETag), aws.ToString(sourcePut.ETag))
	}
	_, err = client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("copied-replace.txt"),
		CopySource:        aws.String(fixture.bucket + "/source.txt"),
		MetadataDirective: types.MetadataDirectiveReplace,
		ContentType:       aws.String("application/json"), Metadata: map[string]string{"replaced": "yes"},
	})
	bloodMust(t, err, "copy replace metadata")
	replacedHead, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("copied-replace.txt")})
	bloodMust(t, err, "head replaced copy")
	if replacedHead.Metadata["replaced"] != "yes" || replacedHead.Metadata["owner"] != "" || aws.ToString(replacedHead.ContentType) != "application/json" {
		t.Fatalf("replaced metadata=%v ct=%q", replacedHead.Metadata, aws.ToString(replacedHead.ContentType))
	}
	_, err = client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("denied-copy.txt"),
		CopySource: aws.String(fixture.bucket + "/source.txt"), CopySourceIfNoneMatch: sourcePut.ETag,
	})
	if code := bloodAPIErrorCode(t, err); code != "PreconditionFailed" {
		t.Fatalf("copy precondition code=%q", code)
	}
}

func bloodWorkspaceCheckConditionalsAndChecksums(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	sourceHead, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("source.txt")})
	bloodMust(t, err, "head source for preconditions")
	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("source.txt"), Body: strings.NewReader("denied"), IfNoneMatch: aws.String("*"),
	})
	if code := bloodAPIErrorCode(t, err); code != "PreconditionFailed" {
		t.Fatalf("put if-none-match code=%q", code)
	}
	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("source.txt"), Body: strings.NewReader("denied"), IfMatch: aws.String(`"stale"`),
	})
	if code := bloodAPIErrorCode(t, err); code != "PreconditionFailed" {
		t.Fatalf("put if-match code=%q", code)
	}
	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("source.txt"), Body: strings.NewReader("replaced"), IfMatch: sourceHead.ETag,
	})
	bloodMust(t, err, "put if-match")
	_, err = client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("source.txt"), IfMatch: sourceHead.ETag,
	})
	if code := bloodAPIErrorCode(t, err); code != "PreconditionFailed" {
		t.Fatalf("get if-match code=%q", code)
	}
	bloodWorkspaceCheckChecksums(t, ctx, client, fixture)
}

func bloodWorkspaceCheckChecksums(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	sum := sha256.Sum256([]byte("checksum body"))
	encoded := base64.StdEncoding.EncodeToString(sum[:])
	_, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("bad-checksum.txt"), Body: strings.NewReader("checksum body"),
		ChecksumSHA256: aws.String("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="),
	})
	if code := bloodAPIErrorCode(t, err); code != "BadDigest" {
		t.Fatalf("bad checksum code=%q", code)
	}
	putChecksum, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("checksum.txt"), Body: strings.NewReader("checksum body"),
		ChecksumSHA256: aws.String(encoded),
	})
	bloodMust(t, err, "put checksum")
	if aws.ToString(putChecksum.ChecksumSHA256) != encoded {
		t.Fatalf("put checksum response=%q", aws.ToString(putChecksum.ChecksumSHA256))
	}
	gotChecksum, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("checksum.txt")})
	bloodMust(t, err, "get checksum")
	if aws.ToString(gotChecksum.ChecksumSHA256) != encoded {
		t.Fatalf("get checksum=%q want %q", aws.ToString(gotChecksum.ChecksumSHA256), encoded)
	}
	_ = gotChecksum.Body.Close()
}

func bloodWorkspaceCheckBatchDelete(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	delOut, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: aws.String(fixture.bucket),
		Delete: &types.Delete{Objects: []types.ObjectIdentifier{
			{Key: aws.String("copied.txt")}, {Key: aws.String("copied-replace.txt")},
		}},
	})
	bloodMust(t, err, "batch delete")
	if len(delOut.Deleted) != 2 {
		t.Fatalf("deleted=%+v", delOut.Deleted)
	}
	for _, key := range []string{"copied.txt", "copied-replace.txt"} {
		if _, err := os.Stat(filepath.Join(fixture.root, key)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists: %v", key, err)
		}
	}
}

func TestBloodWorkspaceServeMultipartAndChecksum(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	if ready["max_multipart_uploads"] == nil {
		t.Fatalf("ready missing max_multipart_uploads: %+v", ready)
	}
	bloodWorkspaceCheckMultipartLifecycle(t, ctx, client, fixture)
	bloodWorkspaceCheckMultipartChecksum(t, ctx, client, fixture)
}

func bloodWorkspaceCheckMultipartLifecycle(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	created, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/data.bin"),
		ContentType: aws.String("application/octet-stream"), Metadata: map[string]string{"part": "one"},
	})
	bloodMust(t, err, "create multipart")
	uploadID := aws.ToString(created.UploadId)
	if uploadID == "" {
		t.Fatal("empty upload id")
	}
	partBody := "hello multipart"
	uploaded, err := client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/data.bin"), UploadId: aws.String(uploadID),
		PartNumber: aws.Int32(1), Body: strings.NewReader(partBody),
	})
	bloodMust(t, err, "upload part")
	listedParts, err := client.ListParts(ctx, &s3.ListPartsInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/data.bin"), UploadId: aws.String(uploadID),
	})
	bloodMust(t, err, "list parts")
	if len(listedParts.Parts) != 1 || aws.ToInt32(listedParts.Parts[0].PartNumber) != 1 || aws.ToInt64(listedParts.Parts[0].Size) != int64(len(partBody)) {
		t.Fatalf("listed parts=%+v", listedParts.Parts)
	}
	listedUploads, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: aws.String(fixture.bucket)})
	bloodMust(t, err, "list multipart uploads")
	if len(listedUploads.Uploads) != 1 || aws.ToString(listedUploads.Uploads[0].UploadId) != uploadID {
		t.Fatalf("listed uploads=%+v", listedUploads.Uploads)
	}
	completed, err := client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/data.bin"), UploadId: aws.String(uploadID),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{
			PartNumber: aws.Int32(1), ETag: uploaded.ETag,
		}}},
	})
	bloodMust(t, err, "complete multipart")
	if aws.ToString(completed.ETag) == "" {
		t.Fatal("completed multipart missing ETag")
	}
	if body, err := os.ReadFile(filepath.Join(fixture.root, "multi", "data.bin")); err != nil || string(body) != partBody {
		t.Fatalf("multipart disk body=%q err=%v", body, err)
	}
	got, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("multi/data.bin")})
	bloodMust(t, err, "head multipart object")
	if got.Metadata["part"] != "one" || aws.ToString(got.ETag) != aws.ToString(completed.ETag) {
		t.Fatalf("multipart meta=%v etag=%q want %q", got.Metadata, aws.ToString(got.ETag), aws.ToString(completed.ETag))
	}
	bloodWorkspaceCheckMultipartAbort(t, ctx, client, fixture)
}

func bloodWorkspaceCheckMultipartAbort(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	aborted, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/aborted.bin"),
	})
	bloodMust(t, err, "create abort multipart")
	abortID := aws.ToString(aborted.UploadId)
	_, err = client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/aborted.bin"), UploadId: aws.String(abortID),
		PartNumber: aws.Int32(1), Body: strings.NewReader("partial"),
	})
	bloodMust(t, err, "upload abort part")
	_, err = client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/aborted.bin"), UploadId: aws.String(abortID),
	})
	bloodMust(t, err, "abort multipart")
	uploadsAfter, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: aws.String(fixture.bucket)})
	bloodMust(t, err, "list uploads after abort")
	if len(uploadsAfter.Uploads) != 0 {
		t.Fatalf("uploads after abort=%+v", uploadsAfter.Uploads)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, "multi", "aborted.bin")); !os.IsNotExist(err) {
		t.Fatalf("aborted key exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.root, ".stow", "serve-uploads.json")); err != nil {
		t.Fatalf("upload registry missing: %v", err)
	}
}

func bloodWorkspaceCheckMultipartChecksum(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	sum := sha256.Sum256([]byte("multipart checksum"))
	encoded := base64.StdEncoding.EncodeToString(sum[:])
	sumCreate, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/checksum.bin"), ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
	})
	bloodMust(t, err, "create checksum multipart")
	sumID := aws.ToString(sumCreate.UploadId)
	sumPart, err := client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/checksum.bin"), UploadId: aws.String(sumID),
		PartNumber: aws.Int32(1), Body: strings.NewReader("multipart checksum"), ChecksumSHA256: aws.String(encoded),
	})
	bloodMust(t, err, "upload checksum part")
	sumDone, err := client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("multi/checksum.bin"), UploadId: aws.String(sumID),
		ChecksumSHA256: aws.String(encoded),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{
			PartNumber: aws.Int32(1), ETag: sumPart.ETag, ChecksumSHA256: aws.String(encoded),
		}}},
	})
	bloodMust(t, err, "complete checksum multipart")
	if aws.ToString(sumDone.ChecksumSHA256) != encoded {
		t.Fatalf("multipart response checksum=%q", aws.ToString(sumDone.ChecksumSHA256))
	}
}

func TestBloodWorkspaceServeQuotaFlagsAndEnforcement(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	// Seed is 4 bytes and 1 object.
	ready, _ := startBloodWorkspaceServe(t, binary, fixture, "--max-bytes", "6", "--max-objects", "2")
	caps, _ := ready["capabilities"].(map[string]any)
	if caps["max_bytes"] != float64(6) || caps["max_objects"] != float64(2) {
		t.Fatalf("ready capabilities=%v", caps)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, client := bloodWorkspaceClientFromReady(t, ready)
	_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("two.txt"), Body: strings.NewReader("ab")})
	bloodMust(t, err, "put filling quota")
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("two.txt"), Body: strings.NewReader("abc")})
	if code := bloodAPIErrorCode(t, err); code != "InsufficientStorage" {
		t.Fatalf("byte quota code=%q", code)
	}
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("three.txt"), Body: strings.NewReader("a")})
	if code := bloodAPIErrorCode(t, err); code != "InsufficientStorage" {
		t.Fatalf("object quota code=%q", code)
	}
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("two.txt"), Body: strings.NewReader("abcde")})
	if code := bloodAPIErrorCode(t, err); code != "InsufficientStorage" {
		t.Fatalf("overwrite quota code=%q", code)
	}
	// Overwrite the seed and replace the second key within the limits.
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("seed.txt"), Body: strings.NewReader("xy")})
	bloodMust(t, err, "overwrite seed")
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("two.txt"), Body: strings.NewReader("abcd")})
	bloodMust(t, err, "replace second key")

	// Multipart part staging counts against the byte quota.
	created, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: aws.String(fixture.bucket), Key: aws.String("large.bin")})
	bloodMust(t, err, "create quota multipart")
	_, err = client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: aws.String(fixture.bucket), Key: aws.String("large.bin"), UploadId: created.UploadId,
		PartNumber: aws.Int32(1), Body: strings.NewReader("12345"),
	})
	if code := bloodAPIErrorCode(t, err); code != "InsufficientStorage" {
		t.Fatalf("multipart quota code=%q", code)
	}
}

func TestBloodWorkspaceServeRejectsWideningQuotaFlags(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["max_bytes"] = 4
		record["max_objects"] = 1
	})
	for _, args := range [][]string{
		{"workspace", "serve", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--max-bytes", "5"},
		{"workspace", "serve", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--max-objects", "2"},
		{"workspace", "serve", "--id", fixture.workspace, "--registry-dir", fixture.registry, "--max-bytes", "-1"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		cmd := exec.CommandContext(ctx, binary, args...)
		output, err := cmd.CombinedOutput()
		timedOut := ctx.Err() != nil
		cancel()
		if err == nil || timedOut {
			t.Fatalf("args=%v expected rejection, err=%v output=%s", args, err, output)
		}
	}
}

func TestBloodWorkspaceServeAdminAndHostReconciliation(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	endpoint, client := bloodWorkspaceClientFromReady(t, ready)
	_, err := client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("api.txt"), Body: strings.NewReader("api")})
	bloodMust(t, err, "put admin key")
	bloodWorkspaceCheckAdminRoutes(t, endpoint, ready)
	bloodWorkspaceCheckHostReconciliation(t, ctx, client, fixture)
}

func bloodWorkspaceCheckAdminRoutes(t *testing.T, endpoint string, ready map[string]any) {
	t.Helper()
	healthResp, err := http.Get(endpoint + "/_stow/health")
	bloodMust(t, err, "health")
	healthBody, _ := io.ReadAll(healthResp.Body)
	_ = healthResp.Body.Close()
	if healthResp.StatusCode != 200 || !bytes.Contains(healthBody, []byte(`"status":"ok"`)) {
		t.Fatalf("health=%d %s", healthResp.StatusCode, healthBody)
	}
	statusResp, err := http.Get(endpoint + "/_stow/status")
	bloodMust(t, err, "status")
	statusBody, _ := io.ReadAll(statusResp.Body)
	_ = statusResp.Body.Close()
	var status struct {
		Mode        string `json:"mode"`
		BucketCount int    `json:"bucket_count"`
		ObjectCount int    `json:"object_count"`
	}
	bloodMust(t, json.Unmarshal(statusBody, &status), "decode status")
	if statusResp.StatusCode != 200 || status.Mode != "local" || status.BucketCount != 1 || status.ObjectCount != 2 {
		t.Fatalf("status=%d %+v body=%s", statusResp.StatusCode, status, statusBody)
	}
	inspectResp, err := http.Get(endpoint + "/_stow/inspect")
	bloodMust(t, err, "inspect")
	inspectBody, _ := io.ReadAll(inspectResp.Body)
	_ = inspectResp.Body.Close()
	var inspect struct {
		Buckets []struct {
			Name        string `json:"name"`
			ObjectCount int    `json:"object_count"`
		} `json:"buckets"`
	}
	if inspectResp.StatusCode != 200 || json.Unmarshal(inspectBody, &inspect) != nil || len(inspect.Buckets) != 1 || inspect.Buckets[0].ObjectCount != 2 {
		t.Fatalf("inspect=%d %s", inspectResp.StatusCode, inspectBody)
	}
	metricsResp, err := http.Get(endpoint + "/_stow/metrics")
	bloodMust(t, err, "metrics")
	metricsBody, _ := io.ReadAll(metricsResp.Body)
	_ = metricsResp.Body.Close()
	if metricsResp.StatusCode != 200 || !bytes.Contains(metricsBody, []byte("stow_multipart_uploads")) {
		t.Fatalf("metrics=%d %s", metricsResp.StatusCode, metricsBody)
	}
	bloodWorkspaceCheckAdminOutbox(t, endpoint, ready)
}

func bloodWorkspaceCheckAdminOutbox(t *testing.T, endpoint string, ready map[string]any) {
	t.Helper()
	unauthRetry, err := http.Post(endpoint+"/_stow/outbox/retry", "application/json", nil)
	bloodMust(t, err, "unauthenticated retry")
	_ = unauthRetry.Body.Close()
	if unauthRetry.StatusCode != 404 {
		t.Fatalf("unauthenticated retry status=%d", unauthRetry.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, endpoint+"/_stow/outbox/retry", nil)
	req.Header.Set("X-Stow-Admin", aws.ToString(aws.String(ready["secret_access_key"].(string))))
	authRetry, err := http.DefaultClient.Do(req)
	bloodMust(t, err, "authenticated retry")
	_ = authRetry.Body.Close()
	if authRetry.StatusCode != 501 {
		t.Fatalf("authenticated retry status=%d", authRetry.StatusCode)
	}
}

func bloodWorkspaceCheckHostReconciliation(t *testing.T, ctx context.Context, client *s3.Client, fixture bloodWorkspaceServeFixture) {
	t.Helper()
	hostPath := filepath.Join(fixture.root, "host.txt")
	if err := os.WriteFile(hostPath, []byte("from host"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(fixture.bucket), Key: aws.String("host.txt")})
	bloodMust(t, err, "get host file")
	hostBody, _ := io.ReadAll(got.Body)
	_ = got.Body.Close()
	if string(hostBody) != "from host" {
		t.Fatalf("host body=%q", hostBody)
	}
	listed, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: aws.String(fixture.bucket)})
	bloodMust(t, err, "list with host file")
	foundHost := false
	for _, item := range listed.Contents {
		if aws.ToString(item.Key) == "host.txt" {
			foundHost = true
		}
	}
	if !foundHost {
		t.Fatalf("host file missing from listing: %+v", listed.Contents)
	}
}

func TestBloodWorkspaceServeLegacyFlagsAndSignalShutdown(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	cmd := exec.Command(binary, "workspace", "serve", "-id", fixture.workspace, "-registry-dir", fixture.registry, "-max-bytes", "6")
	stdout, err := cmd.StdoutPipe()
	bloodMust(t, err, "stdout pipe")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start workspace serve: %v", err)
	}
	ready := bloodReadWorkspaceReady(t, stdout)
	caps, _ := ready["capabilities"].(map[string]any)
	if caps["max_bytes"] != float64(6) {
		t.Fatalf("ready capabilities=%v", caps)
	}
	bloodSignalWorkspaceShutdown(t, cmd)
}

func bloodReadWorkspaceReady(t *testing.T, stdout io.Reader) map[string]any {
	t.Helper()
	readyCh := make(chan map[string]any, 1)
	go func() {
		line, readErr := bufio.NewReader(stdout).ReadString('\n')
		if readErr != nil {
			close(readyCh)
			return
		}
		var ready map[string]any
		if json.Unmarshal([]byte(line), &ready) == nil {
			readyCh <- ready
		}
	}()
	select {
	case ready := <-readyCh:
		if ready == nil {
			t.Fatal("workspace serve exited before readiness")
		}
		return ready
	case <-time.After(10 * time.Second):
		t.Fatal("workspace serve did not report readiness")
		return nil
	}
}

func bloodSignalWorkspaceShutdown(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("signal: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 0 {
			t.Fatalf("workspace serve shutdown err=%v state=%v", err, cmd.ProcessState)
		}
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("workspace serve did not exit on signal")
	}
}
