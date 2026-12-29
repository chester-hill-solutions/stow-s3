package bloodapp

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/workspace"
)

func TestBloodWorkspaceServeMultipartInteroperability(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	opts := workspace.Options{Root: fixture.root, Bucket: fixture.bucket}
	ctx := t.Context()
	store, err := workspace.New(opts)
	bloodMust(t, err, "open workspace from Go")
	created, err := store.CreateMultipartUpload(ctx, fixture.bucket, "from-go.txt", storage.MultipartOptions{
		ContentType: "text/plain", Metadata: map[string]string{"client": "go"},
	})
	bloodMust(t, err, "initiate from Go")
	part, err := store.UploadPart(ctx, created.UploadID, 1, strings.NewReader("from Go"))
	bloodMust(t, err, "stage from Go")
	bloodMust(t, store.Close(), "close Go workspace")

	ready, cmd := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	_, err = client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &fixture.bucket, Key: &created.Key, UploadId: &created.UploadID,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{PartNumber: aws.Int32(1), ETag: &part.ETag}}},
	})
	bloodMust(t, err, "complete Go upload in Blood")
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &fixture.bucket, Key: &created.Key})
	bloodMust(t, err, "read completed metadata")
	bloodCheck(t, head.Metadata["client"] == "go" && aws.ToString(head.ContentType) == "text/plain", "Go upload options lost")
	bloodCheckWorkspaceUploadInGo(t, fixture, client, cmd)
}

func bloodCheckWorkspaceUploadInGo(t *testing.T, fixture bloodWorkspaceServeFixture, client *s3.Client, cmd *exec.Cmd) {
	t.Helper()
	ctx := t.Context()
	key := "from-blood.txt"
	created, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: &fixture.bucket, Key: &key, Metadata: map[string]string{"client": "blood"}, ContentType: aws.String("text/plain"),
	})
	bloodMust(t, err, "initiate from Blood")
	dir := filepath.Join(fixture.root, ".stow", "multipart", *created.UploadId)
	before, err := os.Stat(filepath.Join(dir, "upload.json"))
	bloodMust(t, err, "stat upload owner")
	var last *s3.UploadPartOutput
	for _, payload := range []string{"superseded", "from Blood"} {
		last, err = client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: &fixture.bucket, Key: &key, UploadId: created.UploadId, PartNumber: aws.Int32(1), Body: strings.NewReader(payload),
		})
		bloodMust(t, err, "stage or replace part")
	}
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	after, err := os.Stat(filepath.Join(dir, "upload.json"))
	bloodMust(t, err, "stat owner after replace")
	bloodCheck(t, os.SameFile(before, after), "part replacement rewrote owner")
	store, err := workspace.New(workspace.Options{Root: fixture.root, Bucket: fixture.bucket})
	bloodMust(t, err, "reopen workspace from Go")
	defer store.Close()
	owner, err := store.GetMultipartUpload(ctx, *created.UploadId)
	bloodMust(t, err, "read Blood owner")
	bloodCheck(t, owner.Options.Metadata["client"] == "blood" && owner.Options.ContentType == "text/plain", "owner options: %+v", owner.Options)
	parts, err := store.ListParts(ctx, *created.UploadId)
	bloodMust(t, err, "read Blood parts from Go")
	bloodCheck(t, len(parts) == 1 && parts[0].ETag == *last.ETag && parts[0].Size == 10, "replaced part: %+v", parts)
	meta, err := store.CompleteMultipartUpload(ctx, *created.UploadId, parts)
	bloodMust(t, err, "complete Blood upload in Go")
	bloodCheck(t, meta.Metadata["client"] == "blood" && meta.ContentType == "text/plain", "Blood upload options lost: %+v", meta)
	data, err := os.ReadFile(filepath.Join(fixture.root, key))
	bloodMust(t, err, "read completed object")
	bloodCheck(t, string(data) == "from Blood", "completed data: %q", data)
}

func TestBloodWorkspaceServeCommittedMetadata(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	ready, cmd := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	key := "from-server.txt"
	put, err := client.PutObject(t.Context(), &s3.PutObjectInput{
		Bucket: &fixture.bucket, Key: &key, Body: strings.NewReader("content"),
		Metadata: map[string]string{"client": "blood"}, ContentType: aws.String("text/x-stow"),
	})
	bloodMust(t, err, "put from Blood")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	store, err := workspace.New(workspace.Options{Root: fixture.root, Bucket: fixture.bucket})
	bloodMust(t, err, "open second session in Go")
	meta, err := store.HeadObject(t.Context(), fixture.bucket, key)
	bloodMust(t, err, "read Blood metadata in Go")
	bloodCheck(t, meta.Metadata["client"] == "blood" && meta.ContentType == "text/x-stow" && meta.ETag == *put.ETag, "stored metadata: %+v", meta)
	goKey := "from-embedding.txt"
	_, err = store.PutObject(t.Context(), fixture.bucket, goKey, strings.NewReader("new"), storage.PutOptions{
		ContentType: "text/x-embedded", Metadata: map[string]string{"client": "go"},
	})
	bloodMust(t, err, "put from Go")
	bloodMust(t, store.Close(), "close Go store")
	ready, _ = startBloodWorkspaceServe(t, binary, fixture)
	_, client = bloodWorkspaceClientFromReady(t, ready)
	head, err := client.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &fixture.bucket, Key: &goKey})
	bloodMust(t, err, "read Go metadata in Blood")
	bloodCheck(t, head.Metadata["client"] == "go" && *head.ContentType == "text/x-embedded", "metadata on reopen: %+v", head)
	bloodMust(t, os.WriteFile(filepath.Join(fixture.root, goKey), []byte("old"), 0o600), "same-size host edit")
	fresh, err := client.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &fixture.bucket, Key: &goKey})
	bloodMust(t, err, "read edited file")
	bloodCheck(t, *fresh.ETag != *head.ETag && len(fresh.Metadata) == 0, "stale metadata after host edit: %+v", fresh)
}

func TestBloodWorkspaceServeRefusesCorruptIndex(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	index := filepath.Join(fixture.root, ".stow", "index.json")
	bloodMust(t, os.WriteFile(index, []byte("{"), 0o600), "damage workspace index")
	bloodRefuseWorkspaceServe(t, binary, fixture, "index")
	data, err := os.ReadFile(index)
	bloodMust(t, err, "read invalid index")
	bloodCheck(t, string(data) == "{", "invalid index overwritten")
}

func TestBloodWorkspaceServeEscapedKeys(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	opts := workspace.Options{Root: fixture.root, Bucket: fixture.bucket}
	store, err := workspace.New(opts)
	bloodMust(t, err, "open Go workspace")
	oldKey := "docs/NUL.txt"
	_, err = store.PutObject(t.Context(), fixture.bucket, oldKey, strings.NewReader("old"), storage.PutOptions{})
	bloodMust(t, err, "write escaped object from Go")
	bloodMust(t, store.Close(), "close Go workspace")
	bloodRefuseWorkspaceServe(t, binary, fixture, "quota", "--max-objects", "1")
	ready, cmd := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	old, err := client.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &fixture.bucket, Key: &oldKey})
	bloodMust(t, err, "read Go escaped key")
	bloodCheck(t, aws.ToInt64(old.ContentLength) == 3, "wrong escaped object size")
	keys := []string{"SEED.txt", ".stow/index.json", "docs/odd~key", "docs/sub/file", "docs/sub/other"}
	for _, key := range keys {
		_, err = client.PutObject(t.Context(), &s3.PutObjectInput{Bucket: &fixture.bucket, Key: &key, Body: strings.NewReader(key)})
		bloodMust(t, err, "write "+key)
	}
	bloodCheckPagedWorkspace(t, client, fixture.bucket)
	_, err = client.DeleteObject(t.Context(), &s3.DeleteObjectInput{Bucket: &fixture.bucket, Key: &oldKey})
	bloodMust(t, err, "delete escaped key")
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	seed, err := os.ReadFile(filepath.Join(fixture.root, "seed.txt"))
	bloodMust(t, err, "read untouched seed")
	bloodCheck(t, string(seed) == "seed", "case collision changed seed: %q", seed)
	store, err = workspace.New(opts)
	bloodMust(t, err, "reopen escaped keys in Go")
	defer store.Close()
	for _, key := range keys {
		meta, err := store.HeadObject(t.Context(), fixture.bucket, key)
		bloodMust(t, err, "read escaped key in Go: "+key)
		bloodCheck(t, meta.Size == int64(len(key)), "wrong size for %q: %+v", key, meta)
	}
	_, err = store.HeadObject(t.Context(), fixture.bucket, oldKey)
	bloodCheck(t, errors.Is(err, storage.ErrObjectNotFound), "deleted key still present: %v", err)
}

func bloodCheckPagedWorkspace(t *testing.T, client *s3.Client, bucket string) {
	t.Helper()
	req := &s3.ListObjectsV2Input{Bucket: &bucket, Prefix: aws.String("docs/"), Delimiter: aws.String("/"), MaxKeys: aws.Int32(1)}
	var keys []string
	for range 4 {
		page, err := client.ListObjectsV2(t.Context(), req)
		bloodMust(t, err, "paged workspace list")
		for _, entry := range page.Contents {
			keys = append(keys, aws.ToString(entry.Key))
		}
		for _, entry := range page.CommonPrefixes {
			keys = append(keys, aws.ToString(entry.Prefix))
		}
		if !aws.ToBool(page.IsTruncated) {
			break
		}
		bloodCheck(t, aws.ToString(page.NextContinuationToken) != aws.ToString(req.ContinuationToken), "non-advancing cursor")
		req.ContinuationToken = page.NextContinuationToken
	}
	bloodCheck(t, strings.Join(keys, ",") == "docs/NUL.txt,docs/odd~key,docs/sub/", "paged keys: %v", keys)
}

func TestBloodWorkspaceServeConfinedReads(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	outside := t.TempDir()
	bloodMust(t, os.WriteFile(filepath.Join(outside, "file"), []byte("host"), 0o600), "host fixture")
	bloodMust(t, os.Symlink(outside, filepath.Join(fixture.root, "linked")), "link fixture")
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	input := &s3.HeadObjectInput{Bucket: &fixture.bucket, Key: aws.String("linked/file")}
	_, err := client.HeadObject(t.Context(), input)
	bloodCheck(t, err != nil, "read through linked directory")
	_, err = client.PutObject(t.Context(), &s3.PutObjectInput{Bucket: &fixture.bucket, Key: input.Key, Body: strings.NewReader("edit")})
	bloodCheck(t, err != nil, "wrote through linked directory")
	host, err := os.ReadFile(filepath.Join(outside, "file"))
	bloodMust(t, err, "read host fixture")
	bloodCheck(t, string(host) == "host", "host data changed")
	bloodMust(t, os.Rename(fixture.root, fixture.root+"-old"), "move workspace")
	bloodMust(t, os.MkdirAll(fixture.root, 0o700), "replace root")
	bloodMust(t, os.WriteFile(filepath.Join(fixture.root, "seed.txt"), []byte("different"), 0o600), "replacement fixture")
	_, err = client.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &fixture.bucket, Key: aws.String("seed.txt")})
	bloodCheck(t, err != nil, "accepted a replacement workspace root")
}

func TestBloodWorkspaceServePartIntegrity(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["max_multipart_uploads"] = 1
	})
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	ctx := t.Context()
	input := &s3.CreateMultipartUploadInput{Bucket: &fixture.bucket, Key: aws.String("verified")}
	upload, err := client.CreateMultipartUpload(ctx, input)
	bloodMust(t, err, "create multipart")
	put := &s3.UploadPartInput{Bucket: input.Bucket, Key: input.Key, UploadId: upload.UploadId, PartNumber: aws.Int32(1), Body: strings.NewReader("good")}
	part, err := client.UploadPart(ctx, put)
	bloodMust(t, err, "stage part")
	put.Body, put.ContentMD5 = strings.NewReader("edit"), aws.String("AAAAAAAAAAAAAAAAAAAAAA==")
	_, err = client.UploadPart(ctx, put)
	bloodCheck(t, bloodAPIErrorCode(t, err) == "BadDigest", "accepted a bad MD5 on replacement: %v", err)
	path := filepath.Join(fixture.root, ".stow", "multipart", *upload.UploadId, "part-1")
	record, err := os.ReadFile(path)
	bloodMust(t, err, "read part")
	damaged := append([]byte(nil), record...)
	damaged[len(damaged)-1] ^= 1
	bloodMust(t, os.WriteFile(path, damaged, 0o600), "same-length corruption")
	complete := &s3.CompleteMultipartUploadInput{
		Bucket: input.Bucket, Key: input.Key, UploadId: upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: []types.CompletedPart{{PartNumber: put.PartNumber, ETag: part.ETag}}},
	}
	_, err = client.CompleteMultipartUpload(ctx, complete, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InvalidPart", "corruption response: %v", err)
	_, err = os.Stat(filepath.Join(fixture.root, *input.Key))
	bloodCheck(t, os.IsNotExist(err), "failed completion published an object: %v", err)
	_, err = client.CreateMultipartUpload(ctx, input)
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "failed completion released slot: %v", err)
	bloodMust(t, os.WriteFile(path, record, 0o600), "repair part")
	_, err = client.CompleteMultipartUpload(ctx, complete)
	bloodMust(t, err, "complete repaired part")
	_, err = client.CreateMultipartUpload(ctx, input)
	bloodMust(t, err, "reuse completion slot")
}

func TestBloodWorkspaceServePendingFileSave(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	dir := filepath.Join(fixture.root, ".stow", "file-saves")
	bloodMust(t, os.MkdirAll(dir, 0o700), "create file-save journal")
	bloodMust(t, os.WriteFile(filepath.Join(dir, "pending.json"), []byte("{}"), 0o600), "pending save")
	bloodRefuseWorkspaceServe(t, binary, fixture, "unknown save request")
}

func TestBloodWorkspaceServeSecondaryBuckets(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	other, key := "secondary", "docs/NUL.txt"
	ready, cmd := startBloodWorkspaceServe(t, binary, fixture, "--max-objects", "2", "--max-bytes", "8")
	endpoint, client := bloodWorkspaceClientFromReady(t, ready)
	ctx := t.Context()
	bloodClientCreateBucket(t, ctx, client, other)
	_, err := client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket: &other, Key: &key, CopySource: aws.String(fixture.bucket + "/seed.txt"),
	})
	bloodMust(t, err, "copy from workspace to secondary bucket")
	list, err := client.ListBuckets(ctx, &s3.ListBucketsInput{})
	bloodMust(t, err, "list workspace buckets")
	bloodCheck(t, len(list.Buckets) == 2 && aws.ToString(list.Buckets[0].Name) == other, "list buckets: %v", list.Buckets)
	page, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &other})
	bloodMust(t, err, "list secondary bucket")
	bloodCheck(t, len(page.Contents) == 1 && aws.ToString(page.Contents[0].Key) == key, "listed wrong objects: %v", page.Contents)
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: &fixture.bucket, Key: &key, Body: strings.NewReader("")})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "InsufficientStorage", "ignored secondary reservation: %v", err)
	_, err = client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &other})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "BucketNotEmpty", "deleted nonempty bucket: %v", err)
	var status struct {
		Buckets int `json:"bucket_count"`
		Objects int `json:"object_count"`
	}
	bloodMust(t, json.Unmarshal(bloodHTTPGet(t, endpoint+"/_stow/status"), &status), "decode workspace usage")
	bloodCheck(t, status.Buckets == 2 && status.Objects == 2, "incomplete usage: %+v", status)
	bloodSignalShutdown(t, cmd, syscall.SIGTERM)
	bloodRefuseWorkspaceServe(t, binary, fixture, "quota", "--max-objects", "1")
	bloodRefuseWorkspaceServe(t, binary, fixture, "quota", "--max-bytes", "7")
	ready, _ = startBloodWorkspaceServe(t, binary, fixture)
	_, client = bloodWorkspaceClientFromReady(t, ready)
	bloodDeleteSecondaryBucket(t, client, fixture.bucket, other, key)
}

func bloodDeleteSecondaryBucket(t *testing.T, client *s3.Client, primary, other, key string) {
	t.Helper()
	ctx := t.Context()
	_, err := client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket: &primary, Key: &key, CopySource: aws.String(other + "/" + key),
	})
	bloodMust(t, err, "copy from secondary after restart")
	_, err = client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &other, Key: &key})
	bloodMust(t, err, "delete secondary object")
	child := "nested/dir/key"
	_, err = client.PutObject(ctx, &s3.PutObjectInput{Bucket: &other, Key: &child, Body: strings.NewReader("file")})
	bloodMust(t, err, "write nested secondary key")
	_, err = client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &other, Key: &child})
	bloodMust(t, err, "prune empty secondary directories")
	upload, err := client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &other, Key: &key})
	bloodMust(t, err, "initiate secondary multipart")
	inPrimary, err := client.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{Bucket: &primary})
	bloodMust(t, err, "list primary uploads")
	bloodCheck(t, len(inPrimary.Uploads) == 0, "leaked upload across buckets")
	_, err = client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &other})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "BucketNotEmpty", "deleted bucket with pending upload: %v", err)
	_, err = client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{Bucket: &other, Key: &key, UploadId: upload.UploadId})
	bloodMust(t, err, "abort pending upload")
	_, err = client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &other})
	bloodMust(t, err, "delete empty bucket")
	_, err = client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &other})
	bloodCheck(t, err != nil, "deleted bucket still exists")
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &primary, Key: &key})
	bloodMust(t, err, "primary object should survive")
	bloodCheck(t, aws.ToInt64(head.ContentLength) == 4, "wrong primary bytes")
}

func TestBloodWorkspaceServeBucketAuthority(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	rewriteBloodWorkspaceRecord(t, fixture.registry, fixture.workspace, func(record map[string]any) {
		record["authority_mask"] = 8 // object.list only
	})
	ready, _ := startBloodWorkspaceServe(t, binary, fixture)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	_, err := client.ListBuckets(t.Context(), &s3.ListBucketsInput{})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "AccessDenied", "bucket list allowed: %v", err)
	_, err = client.GetBucketLocation(t.Context(), &s3.GetBucketLocationInput{Bucket: &fixture.bucket})
	bloodCheck(t, bloodAPIErrorCode(t, err) == "AccessDenied", "bucket metadata allowed: %v", err)
	_, err = client.ListObjectsV2(t.Context(), &s3.ListObjectsV2Input{Bucket: &fixture.bucket})
	bloodMust(t, err, "object list authorized")
}

func TestBloodWorkspaceServeLargeDownload(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	fixture := prepareBloodWorkspaceServe(t, binary)
	key := "large.bin"
	// Host files and completed multipart objects can exceed both a single
	// request's limit and the HTTP library's default 16 MiB reply buffer.
	const size = 17 << 20
	f, err := os.Create(filepath.Join(fixture.root, key))
	bloodMust(t, err, "create large file")
	_, err = f.WriteAt([]byte("end"), size-3)
	bloodMust(t, err, "write last bytes")
	bloodMust(t, f.Close(), "close large file")
	ready, _ := startBloodWorkspaceServe(t, binary, fixture, "--max-request-bytes", "1024")
	_, client := bloodWorkspaceClientFromReady(t, ready)
	result, err := client.GetObject(t.Context(), &s3.GetObjectInput{Bucket: &fixture.bucket, Key: &key}, func(o *s3.Options) {
		o.RetryMaxAttempts = 1
	})
	bloodMust(t, err, "get large object")
	defer result.Body.Close()
	_, err = io.CopyN(io.Discard, result.Body, size-3)
	bloodMust(t, err, "read large object")
	tail, err := io.ReadAll(result.Body)
	bloodMust(t, err, "read tail")
	bloodCheck(t, string(tail) == "end", "wrong final bytes: %.16q", tail)
}

func TestBloodWorkspaceServeSelectedListing(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	f := prepareBloodWorkspaceServe(t, binary)
	ready, _ := startBloodWorkspaceServe(t, binary, f)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	name := filepath.Join(f.root, "z", "host.txt")
	bloodMust(t, os.Mkdir(filepath.Dir(name), 0700), "create subdirectory")
	bloodMust(t, os.WriteFile(name, []byte("host"), 0000), "write non-readable object")
	ctx := t.Context()
	list := func(prefix, delimiter string, limit int32) (*s3.ListObjectsV2Output, error) {
		return client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket: &f.bucket, Prefix: &prefix, Delimiter: &delimiter, MaxKeys: &limit,
		}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
	}
	// Only selected objects need metadata. The other names still participate
	// in grouping, ordering and truncation even if their contents are private.
	empty, err := list("absent/", "", 1)
	bloodMust(t, err, "absent prefix")
	bloodCheck(t, aws.ToInt32(empty.KeyCount) == 0 && !aws.ToBool(empty.IsTruncated), "empty page: %+v", empty)
	first, err := list("", "", 1)
	bloodMust(t, err, "first object")
	bloodCheck(t, len(first.Contents) == 1 && aws.ToString(first.Contents[0].Key) == "seed.txt" && aws.ToBool(first.IsTruncated), "first page: %+v", first)
	groups, err := list("z", "/", 1)
	bloodMust(t, err, "grouped page")
	bloodCheck(t, len(groups.Contents) == 0 && len(groups.CommonPrefixes) == 1 && aws.ToString(groups.CommonPrefixes[0].Prefix) == "z/", "grouped page: %+v", groups)
	if _, readErr := os.ReadFile(name); errors.Is(readErr, os.ErrPermission) {
		_, err = list("z/", "", 1)
		bloodCheck(t, err != nil && bloodAPIErrorCode(t, err) == "InternalError", "unreadable selected object: %v", err)
		_, err = client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: &f.bucket, Key: aws.String("z/host.txt"), IfNoneMatch: aws.String("*"), Body: strings.NewReader("lost"),
		}, func(o *s3.Options) { o.RetryMaxAttempts = 1 })
		bloodCheck(t, err != nil && bloodAPIErrorCode(t, err) == "InternalError", "indeterminate conditional write: %v", err)
	}
	bloodMust(t, os.Chmod(name, 0600), "make selected object readable")
	raw, err := os.ReadFile(name)
	bloodMust(t, err, "read protected file")
	bloodCheck(t, string(raw) == "host", "conditional write replaced protected bytes: %q", raw)
	before, err := list("z/", "", 1)
	bloodMust(t, err, "read selected object")
	st, err := os.Stat(name)
	bloodMust(t, err, "stat selected object")
	bloodMust(t, os.WriteFile(name, []byte("edit"), 0600), "same-size edit")
	bloodMust(t, os.Chtimes(name, st.ModTime(), st.ModTime()), "restore modification time")
	after, err := list("z/", "", 1)
	bloodMust(t, err, "read updated object")
	bloodCheck(t, len(before.Contents) == 1 && len(after.Contents) == 1 && aws.ToString(before.Contents[0].ETag) != aws.ToString(after.Contents[0].ETag), "stale host edit: %+v", after)
}

func TestBloodWorkspaceServeCopyRequiresBothGrants(t *testing.T) {
	binary := os.Getenv("STOW_BLOOD_APP")
	if binary == "" {
		t.Skip("STOW_BLOOD_APP not set")
	}
	f := prepareBloodWorkspaceServe(t, binary)
	rewriteBloodWorkspaceRecord(t, f.registry, f.workspace, func(record map[string]any) {
		record["authority_mask"] = 2 // object.write only
	})
	ready, _ := startBloodWorkspaceServe(t, binary, f)
	_, client := bloodWorkspaceClientFromReady(t, ready)
	for _, bucket := range []string{f.bucket, "not-created"} {
		_, err := client.CopyObject(t.Context(), &s3.CopyObjectInput{
			Bucket: &f.bucket, Key: aws.String("copy"), CopySource: aws.String(bucket + "/seed.txt"),
		})
		bloodCheck(t, err != nil && bloodAPIErrorCode(t, err) == "AccessDenied", "copy from %s: %v", bucket, err)
	}
	_, err := os.Stat(filepath.Join(f.root, "copy"))
	bloodCheck(t, errors.Is(err, os.ErrNotExist), "refused copy created destination: %v", err)
}
