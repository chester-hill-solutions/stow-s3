//go:build cgo && (darwin || linux)

package blood

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func TestBloodMemoryStoreSmoke(t *testing.T) {
	store, err := NewMemoryStore()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "alpha"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	meta, err := store.PutObject(ctx, "alpha", "dir/hello.txt", bytes.NewReader([]byte("hello")), storage.PutOptions{
		ContentType: "text/plain",
		Metadata:    map[string]string{"owner": "blood"},
	})
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if meta.ETag != `"5d41402abc4b2a76b9719d911017c592"` || meta.Size != 5 {
		t.Fatalf("meta = %+v", meta)
	}
	rc, got, err := store.GetObject(ctx, "alpha", "dir/hello.txt")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "hello" || got.Metadata["owner"] != "blood" || got.ContentType != "text/plain" {
		t.Fatalf("get = %q %+v", body, got)
	}
	list, err := store.ListObjectsV2(ctx, "alpha", storage.ListOptions{})
	if err != nil || len(list.Objects) != 1 {
		t.Fatalf("list = %+v err=%v", list, err)
	}
	if err := store.DeleteObject(ctx, "alpha", "dir/hello.txt"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := store.HeadObject(ctx, "alpha", "dir/hello.txt"); !errors.Is(err, storage.ErrObjectNotFound) {
		t.Fatalf("head after delete = %v", err)
	}
}

func TestBloodMultipartSmoke(t *testing.T) {
	store, err := NewMemoryStore()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "uploads"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	upload, err := store.CreateMultipartUpload(ctx, "uploads", "big.bin", storage.MultipartOptions{
		ContentType: "application/octet-stream",
		Metadata:    map[string]string{"a": "b"},
	})
	if err != nil {
		t.Fatalf("create upload: %v", err)
	}
	part, err := store.UploadPart(ctx, upload.UploadID, 1, bytes.NewReader([]byte("hello")))
	if err != nil {
		t.Fatalf("upload part: %v", err)
	}
	meta, err := store.CompleteMultipartUpload(ctx, upload.UploadID, []storage.PartInfo{*part})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if meta.Size != 5 || meta.ContentType != "application/octet-stream" || meta.ETag != part.ETag {
		t.Fatalf("meta = %+v", meta)
	}
	rc, _, err := store.GetObject(ctx, "uploads", "big.bin")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "hello" {
		t.Fatalf("body = %q", body)
	}
}

func TestBloodFilesystemOpenExplainsLayoutRefusals(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "buckets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".stow.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	checkRefusal := func(want string, count int) {
		t.Helper()
		store, err := NewFilesystemStore(dir)
		if err == nil {
			_ = store.Close()
			t.Fatal("opened a conflicting layout")
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("open: %v, want %q", err, want)
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != count {
			t.Fatalf("refusal changed directory entries: %v %v", entries, err)
		}
		if info, err := os.Stat(filepath.Join(dir, "buckets")); err != nil || !info.IsDir() {
			t.Fatalf("refusal replaced the legacy directory: %v", err)
		}
	}
	checkRefusal("stow-s3 migrate --from COPY --to NEW", 2)
	// A leaked lock or stale diagnostic would hide the mixed layout.
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	checkRefusal("recover from separate backups", 3)
	if data, err := os.ReadFile(path); err != nil || string(data) != "{}" {
		t.Fatalf("refusal changed state.json: %q %v", data, err)
	}
}

func TestBloodFilesystemStorePersistsAcrossReopen(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "persist"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	meta, err := store.PutObject(ctx, "persist", "dir/object.txt", bytes.NewReader([]byte("durable")), storage.PutOptions{
		ContentType: "text/plain",
		Metadata:    map[string]string{"owner": "blood"},
	})
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	rc, got, err := reopened.GetObject(ctx, "persist", "dir/object.txt")
	if err != nil {
		t.Fatalf("get after reopen: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "durable" || got.ETag != meta.ETag || got.Metadata["owner"] != "blood" {
		t.Fatalf("reopened get = %q %+v", body, got)
	}
	buckets, err := reopened.ListBuckets(ctx)
	if err != nil || len(buckets) != 1 || buckets[0].Name != "persist" {
		t.Fatalf("buckets = %+v err=%v", buckets, err)
	}
}

func TestBloodGuardedWrite(t *testing.T) {
	store, err := NewMemoryStore()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "guarded"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	first, err := store.PutObject(ctx, "guarded", "doc", bytes.NewReader([]byte("one")), storage.PutOptions{
		ContentType: "text/plain",
		Metadata: map[string]string{
			"x-amz-meta-z": "last",
			"x-amz-meta-a": "<one>&\"two\"\\\n",
			"x-amz-meta-m": "héllo",
		},
		Guard: &storage.WriteGuard{Absent: true},
	})
	if err != nil {
		t.Fatalf("guarded create: %v", err)
	}
	if _, err := store.PutObject(ctx, "guarded", "doc", bytes.NewReader([]byte("two")), storage.PutOptions{
		Guard: &storage.WriteGuard{Absent: true},
	}); !errors.Is(err, storage.ErrSaveConflict) {
		t.Fatalf("guarded create over existing = %v, want ErrSaveConflict", err)
	}
	fingerprint := storage.ObjectFingerprint(*first, []byte("one"))
	second, err := store.PutObject(ctx, "guarded", "doc", bytes.NewReader([]byte("two")), storage.PutOptions{
		Guard: &storage.WriteGuard{Fingerprint: fingerprint},
	})
	if err != nil {
		t.Fatalf("guarded replace with matching fingerprint: %v", err)
	}
	if _, err := store.PutObject(ctx, "guarded", "doc", bytes.NewReader([]byte("three")), storage.PutOptions{
		Guard: &storage.WriteGuard{Fingerprint: fingerprint},
	}); !errors.Is(err, storage.ErrSaveConflict) {
		t.Fatalf("guarded replace with stale fingerprint = %v, want ErrSaveConflict", err)
	}
	if meta, err := store.HeadObject(ctx, "guarded", "doc"); err != nil || meta.VersionID != second.VersionID {
		t.Fatalf("head = %+v err=%v", meta, err)
	}
}

func TestBloodChecksumAndConditionalCopy(t *testing.T) {
	store, err := NewMemoryStore()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "checks"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	body := []byte("the quick brown fox")
	good, err := storage.ComputeChecksum("CRC32", body)
	if err != nil {
		t.Fatalf("checksum: %v", err)
	}
	meta, err := store.PutObject(ctx, "checks", "source", bytes.NewReader(body), storage.PutOptions{
		ChecksumAlgorithm: "crc32",
		ChecksumValue:     good,
	})
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if meta.ChecksumAlgorithm != "CRC32" || meta.ChecksumValue != good {
		t.Fatalf("checksum meta = %+v", meta)
	}
	if _, err := store.PutObject(ctx, "checks", "bad", bytes.NewReader(body), storage.PutOptions{
		ChecksumAlgorithm: "CRC32",
		ChecksumValue:     "AAAA",
	}); !errors.Is(err, storage.ErrChecksumMismatch) {
		t.Fatalf("bad checksum = %v, want ErrChecksumMismatch", err)
	}
	if _, err := store.CopyObjectCond(ctx, storage.CopyRequest{
		SourceBucket: "checks", SourceKey: "source", DestBucket: "checks", DestKey: "target",
		Options: storage.CopyOptions{SourceIfMatch: meta.ETag},
	}); err != nil {
		t.Fatalf("conditional copy: %v", err)
	}
	if _, err := store.CopyObjectCond(ctx, storage.CopyRequest{
		SourceBucket: "checks", SourceKey: "source", DestBucket: "checks", DestKey: "target2",
		Options: storage.CopyOptions{SourceIfNoneMatch: meta.ETag},
	}); !errors.Is(err, storage.ErrPreconditionFailed) {
		t.Fatalf("conditional copy failure = %v, want ErrPreconditionFailed", err)
	}
}

func TestBloodFilesystemPersistsMultipartUpload(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "uploads"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	upload, err := store.CreateMultipartUpload(ctx, "uploads", "pending", storage.MultipartOptions{
		ContentType: "text/plain", Metadata: map[string]string{"k": "v"},
	})
	if err != nil {
		t.Fatalf("create upload: %v", err)
	}
	part, err := store.UploadPart(ctx, upload.UploadID, 1, bytes.NewReader([]byte("part")))
	if err != nil {
		t.Fatalf("upload part: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	got, err := reopened.GetMultipartUpload(ctx, upload.UploadID)
	if err != nil {
		t.Fatalf("get upload after reopen: %v", err)
	}
	if got.Options.ContentType != "text/plain" || got.Options.Metadata["k"] != "v" {
		t.Fatalf("upload options after reopen = %+v", got.Options)
	}
	meta, err := reopened.CompleteMultipartUpload(ctx, upload.UploadID, []storage.PartInfo{*part})
	if err != nil {
		t.Fatalf("complete after reopen: %v", err)
	}
	if meta.Size != 4 || meta.ContentType != "text/plain" {
		t.Fatalf("completed meta = %+v", meta)
	}
}

func TestBloodRejectsInvalidUTF8Key(t *testing.T) {
	store, err := NewMemoryStore()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "keys"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	bad := "bad\xffkey"
	if _, err := store.PutObject(ctx, "keys", bad, bytes.NewReader([]byte("x")), storage.PutOptions{}); !errors.Is(err, storage.ErrInvalidKey) {
		t.Fatalf("put invalid UTF-8 key = %v, want ErrInvalidKey", err)
	}
	if err := store.DeleteObject(ctx, "keys", bad); !errors.Is(err, storage.ErrInvalidKey) {
		t.Fatalf("delete invalid UTF-8 key = %v, want ErrInvalidKey", err)
	}
	if _, err := store.PutObject(ctx, "keys", "good", bytes.NewReader([]byte("x")), storage.PutOptions{}); err != nil {
		t.Fatalf("put good: %v", err)
	}
	deleted, err := store.DeleteObjects(ctx, "keys", []string{"good", bad, "later"})
	if !errors.Is(err, storage.ErrInvalidKey) {
		t.Fatalf("batch delete invalid UTF-8 key = %v, want ErrInvalidKey", err)
	}
	if len(deleted) != 1 || deleted[0] != "good" {
		t.Fatalf("deleted = %v, want [good]", deleted)
	}
}

func assertBloodSaveReplayConflicts(t *testing.T, store *Store, ctx context.Context, opts storage.PutOptions) {
	t.Helper()
	if _, _, err := store.ReplaySaveRequest(ctx, "saved", "report", []byte("different"), opts); !errors.Is(err, storage.ErrSaveRequestConflict) {
		t.Fatalf("conflicting replay = %v, want ErrSaveRequestConflict", err)
	}
	if _, err := store.ResolveSaveRequest(ctx, "saved", "different", opts.RequestKey); !errors.Is(err, storage.ErrSaveRequestConflict) {
		t.Fatalf("resolve for another key = %v, want ErrSaveRequestConflict", err)
	}
	if _, _, err := store.ReplaySaveRequest(ctx, "saved", "report", []byte("first"), storage.PutOptions{RequestKey: "", Guard: &storage.WriteGuard{Absent: true}}); !errors.Is(err, storage.ErrInvalidSaveRequest) {
		t.Fatalf("replay with empty request key = %v, want ErrInvalidSaveRequest", err)
	}
}

func assertBloodSaveResolveAfterReopen(t *testing.T, reopened *Store, ctx context.Context, opts storage.PutOptions, original *storage.ObjectMeta) {
	t.Helper()
	receipt, err := reopened.ResolveSaveRequest(ctx, "saved", "report", opts.RequestKey)
	if err != nil || receipt.Meta == nil || receipt.Meta.VersionID != original.VersionID {
		t.Fatalf("resolve after reopen = %+v err=%v", receipt, err)
	}
	if _, err := reopened.ResolveSaveRequest(ctx, "saved", "report", "never-written"); !errors.Is(err, storage.ErrSaveRequestNotFound) {
		t.Fatalf("resolve missing = %v, want ErrSaveRequestNotFound", err)
	}
}

func TestBloodSaveRequestReplayAndResolve(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "saved"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	opts := storage.PutOptions{
		RequestKey:  "first-save",
		ContentType: "text/plain",
		Metadata:    map[string]string{"state": "first"},
		Guard:       &storage.WriteGuard{Absent: true},
	}
	original, err := store.PutObject(ctx, "saved", "report", bytes.NewReader([]byte("first")), opts)
	if err != nil {
		t.Fatalf("put with request key: %v", err)
	}
	if _, err := store.PutObject(ctx, "saved", "report", bytes.NewReader([]byte("later")), storage.PutOptions{}); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	receipt, found, err := store.ReplaySaveRequest(ctx, "saved", "report", []byte("first"), opts)
	if err != nil || !found || receipt.Meta == nil || receipt.Meta.VersionID != original.VersionID {
		t.Fatalf("replay = %+v found=%v err=%v", receipt, found, err)
	}
	assertBloodSaveReplayConflicts(t, store, ctx, opts)
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	reopened, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	assertBloodSaveResolveAfterReopen(t, reopened, ctx, opts, original)
}

func assertBloodRangeReads(t *testing.T, reopened *Store, ctx context.Context) {
	t.Helper()
	ranged, ok := interface{}(reopened).(storage.RangeStore)
	if !ok {
		t.Fatal("blood store does not implement storage.RangeStore")
	}
	rc, meta, err := ranged.OpenObjectRange(ctx, "ranges", "key", storage.ObjectRange{Offset: 2, Length: 4})
	if err != nil {
		t.Fatalf("open range: %v", err)
	}
	body, _ := io.ReadAll(rc)
	rc.Close()
	if string(body) != "2345" || meta.Size != 10 {
		t.Fatalf("range body=%q meta=%+v; want 2345 and full size 10", body, meta)
	}
	rc2, _, err := reopened.GetObject(ctx, "ranges", "key")
	if err != nil {
		t.Fatalf("get after reopen: %v", err)
	}
	full, _ := io.ReadAll(rc2)
	rc2.Close()
	if string(full) != "0123456789" {
		t.Fatalf("full body = %q", full)
	}
}

func TestBloodRangeReadAndRawFilesystemState(t *testing.T) {
	dir := t.TempDir()
	store, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "ranges"); err != nil {
		t.Fatalf("create bucket: %v", err)
	}
	if _, err := store.PutObject(ctx, "ranges", "key", bytes.NewReader([]byte("0123456789")), storage.PutOptions{}); err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	state, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	if strings.Contains(string(state), "MDEyMzQ1Njc4OQ==") {
		t.Fatalf("state.json still embeds the base64 object body")
	}
	entries, err := os.ReadDir(filepath.Join(dir, "bodies"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("body files = %v, err=%v; want one raw body", entries, err)
	}
	reopened, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer reopened.Close()
	assertBloodRangeReads(t, reopened, ctx)
}
