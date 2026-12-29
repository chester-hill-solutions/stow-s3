package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func TestQuotaHeadDoesNotAdoptHostFile(t *testing.T) {
	store, err := New(Options{Root: t.TempDir(), Bucket: "bucket"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	path := filepath.Join(store.Root(), "host.txt")
	if err := os.WriteFile(path, []byte("host data"), 0o600); err != nil {
		t.Fatal(err)
	}
	indexBefore, err := os.ReadFile(indexPath(store.Root()))
	if err != nil {
		t.Fatal(err)
	}
	quota := store.QuotaStore()
	meta, err := quota.HeadObject(context.Background(), "bucket", "host.txt")
	if err != nil || meta.Size != int64(len("host data")) {
		t.Fatalf("quota head = %+v, %v", meta, err)
	}
	if _, found := store.objectIndex.entry("bucket", "host.txt"); found {
		t.Fatal("quota head adopted host file")
	}
	indexAfter, _ := os.ReadFile(indexPath(store.Root()))
	if string(indexBefore) != string(indexAfter) {
		t.Fatal("quota head wrote index")
	}
}

func TestQuotaHeadReadsEscapedPrimaryAndSecondaryWithoutReconcile(t *testing.T) {
	store, err := New(Options{Root: t.TempDir(), Bucket: "primary"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()
	if err := store.CreateBucket(ctx, "secondary"); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("x", 260)
	for _, bucket := range []string{"primary", "secondary"} {
		if _, err := store.PutObject(ctx, bucket, key, bytes.NewReader([]byte("before")), storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
		indexBefore, err := os.ReadFile(indexPath(store.Root()))
		if err != nil {
			t.Fatal(err)
		}
		path := EscapedPath(store.Root(), bucket, key)
		if err := os.WriteFile(path, []byte("after-size"), 0o600); err != nil {
			t.Fatal(err)
		}
		meta, err := store.QuotaStore().HeadObject(ctx, bucket, key)
		if err != nil || meta.Size != int64(len("after-size")) {
			t.Fatalf("quota head bucket=%s meta=%+v error=%v", bucket, meta, err)
		}
		page, err := store.QuotaStore().ListObjectsV2(ctx, bucket, storage.ListOptions{})
		if err != nil || len(page.Objects) != 1 || page.Objects[0].Size != meta.Size {
			t.Fatalf("quota page bucket=%s page=%+v error=%v", bucket, page, err)
		}
		indexAfter, err := os.ReadFile(indexPath(store.Root()))
		if err != nil || string(indexBefore) != string(indexAfter) {
			t.Fatalf("quota head reconciled escaped entry bucket=%s error=%v", bucket, err)
		}
	}
	assertEscapedBucketRetained(t, store, key)
}

// The secondary bucket has no natural files. An escaped object still makes it nonempty.
func assertEscapedBucketRetained(t *testing.T, store *Store, key string) {
	t.Helper()
	ctx := t.Context()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := store.DeleteBucket(cancelled, "secondary"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled delete: %v", err)
	}
	if err := store.DeleteBucket(ctx, "secondary"); !errors.Is(err, storage.ErrBucketNotEmpty) {
		t.Fatalf("delete with escaped object: %v", err)
	}
	view := store.QuotaStore()
	for _, tc := range []struct {
		ctx         context.Context
		bucket, key string
		want        error
	}{
		{cancelled, "secondary", key, context.Canceled},
		{ctx, "secondary", "", storage.ErrInvalidKey},
		{ctx, "missing", key, storage.ErrBucketNotFound},
	} {
		if meta, err := view.HeadObject(tc.ctx, tc.bucket, tc.key); !errors.Is(err, tc.want) || meta != nil {
			t.Errorf("quota head: %v, %v; want %v", meta, err, tc.want)
		}
	}
	usage, err := view.(storage.ObjectUsageStore).ScanObjectUsage(ctx, "secondary")
	if err != nil || usage.Objects != 1 || usage.Bytes != int64(len("after-size")) {
		t.Fatalf("retained inventory: %+v, %v", usage, err)
	}
}

func TestQuotaScanSeesHostChangesAndEscapedKeys(t *testing.T) {
	store, err := New(Options{Root: t.TempDir(), Bucket: "bucket"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	scanner, ok := store.QuotaStore().(storage.ObjectUsageStore)
	if !ok {
		t.Fatal("workspace accounting still requires a directory walk per listing page")
	}
	for i := range 1001 {
		path := filepath.Join(store.Root(), fmt.Sprintf("seed-%04d", i))
		if err := os.WriteFile(path, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const key = "prefix//item"
	if _, err := store.PutObject(t.Context(), "bucket", key, strings.NewReader("more"), storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}
	check := func(objects, size int64) {
		t.Helper()
		got, err := scanner.ScanObjectUsage(t.Context(), "bucket")
		if err != nil || got.Objects != objects || got.Bytes != size {
			t.Fatalf("usage %+v, %v; want %d objects, %d bytes", got, err, objects, size)
		}
	}
	check(1002, 3007)
	if err := os.WriteFile(EscapedPath(store.Root(), "bucket", key), []byte("expanded"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(store.Root(), "seed-0007")); err != nil {
		t.Fatal(err)
	}
	check(1001, 3008)
	assertQuotaScanRefusals(t, scanner)
}

func assertQuotaScanRefusals(t *testing.T, scanner storage.ObjectUsageStore) {
	t.Helper()
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := scanner.ScanObjectUsage(cancelled, "bucket"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
	if _, err := scanner.ScanObjectUsage(t.Context(), "other"); !errors.Is(err, storage.ErrBucketNotFound) {
		t.Fatalf("missing bucket: %v", err)
	}
}

func TestQuotaScanPrefersRecordedEscapedFile(t *testing.T) {
	store, err := New(Options{Root: t.TempDir(), Bucket: "bucket"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	for _, key := range []string{"Report", "report"} {
		if _, err := store.PutObject(ctx, "bucket", key, strings.NewReader("12345678"), storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(store.Root(), "Report")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store.Root(), "report"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	view := store.QuotaStore()
	meta, err := view.HeadObject(ctx, "bucket", "report")
	if err != nil || meta.Size != 8 {
		t.Fatalf("head %+v: %v", meta, err)
	}
	usage, err := view.(storage.ObjectUsageStore).ScanObjectUsage(ctx, "bucket")
	if err != nil || usage.Bytes != meta.Size || usage.Objects != 1 {
		t.Errorf("usage %+v: %v", usage, err)
	}
	page, err := view.ListObjectsV2(ctx, "bucket", storage.ListOptions{})
	if err != nil || len(page.Objects) != 1 || page.Objects[0].Key != "report" || page.Objects[0].Size != meta.Size {
		t.Errorf("page %+v: %v", page, err)
	}
}

func TestQuotaInventoryUnavailableDuringRecoveryAndAfterClose(t *testing.T) {
	store, err := New(Options{Root: t.TempDir(), Bucket: "bucket"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	view := store.QuotaStore()
	assertUnavailable := func(want error) {
		t.Helper()
		_, head := view.HeadObject(ctx, "bucket", "key")
		_, listing := store.ListObjectsV2(ctx, "bucket", storage.ListOptions{})
		_, scan := view.(storage.ObjectUsageStore).ScanObjectUsage(ctx, "bucket")
		_, bucket := store.HeadBucket(ctx, "bucket")
		_, buckets := store.ListBuckets(ctx)
		for _, got := range []error{head, listing, scan, bucket, buckets, store.CreateBucket(ctx, "other"), store.DeleteBucket(ctx, "other")} {
			if !errors.Is(got, want) {
				t.Errorf("inventory state: %v, want %v", got, want)
			}
		}
	}
	marker := InternalPath(store.Root(), multipartCompletion)
	if err := os.WriteFile(marker, []byte("pending"), 0600); err != nil {
		t.Fatal(err)
	}
	assertUnavailable(storage.ErrWorkspaceFileBlocked)
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	assertUnavailable(ErrClosed)
}
