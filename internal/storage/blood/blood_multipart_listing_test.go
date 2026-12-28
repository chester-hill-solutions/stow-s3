//go:build cgo && (darwin || linux)

package blood

import (
	"errors"
	"slices"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func TestMultipartGroupedWirePage(t *testing.T) {
	ctx := t.Context()
	store, err := NewMemoryStore()
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.CreateBucket(ctx, "uploads"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"a/雪&/x", "a/雪&/y", "a/龍"} {
		if _, err := store.CreateMultipartUpload(ctx, "uploads", key, storage.MultipartOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	checkGroupedPages(t, store)
}

func checkGroupedPages(t *testing.T, store storage.MultipartStore) {
	t.Helper()
	ctx := t.Context()
	opts := storage.MultipartListOptions{Prefix: "a/", Delimiter: "/", MaxUploads: 1}
	page, err := store.ListMultipartUploads(ctx, "uploads", opts)
	if err != nil {
		t.Fatal(err)
	}
	if !page.IsTruncated || page.NextKeyMarker != "a/雪&/" || page.NextUploadIDMarker != "" ||
		len(page.Uploads) != 0 || !slices.Equal(page.CommonPrefixes, []string{"a/雪&/"}) {
		t.Fatalf("grouped page: %+v", page)
	}
	opts.KeyMarker = page.NextKeyMarker
	last, err := store.ListMultipartUploads(ctx, "uploads", opts)
	if err != nil {
		t.Fatal(err)
	}
	if last.IsTruncated || len(last.CommonPrefixes) != 0 || len(last.Uploads) != 1 || last.Uploads[0].Key != "a/龍" {
		t.Fatalf("after grouped marker: %+v", last)
	}
	opts.KeyMarker, opts.UploadIDMarker = "a/龍", "removed"
	if page, err := store.ListMultipartUploads(ctx, "uploads", opts); !errors.Is(err, storage.ErrInvalidUploadMarker) || page != nil {
		t.Fatalf("missing marker: %+v, %v", page, err)
	}
}
