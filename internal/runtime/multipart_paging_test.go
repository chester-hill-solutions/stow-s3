package runtime

import (
	"context"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

type pagedUploadStore struct{ *storage.MemoryStore }

func (s pagedUploadStore) ListMultipartUploads(_ context.Context, bucket string, opts storage.MultipartListOptions) (*storage.MultipartListResult, error) {
	opts.MaxUploads = 1
	return storage.PaginateMultipartUploads([]storage.MultipartUpload{
		{Bucket: bucket, Key: "same", UploadID: "z"},
		{Bucket: bucket, Key: "same", UploadID: "a", Initiated: time.Unix(1, 0)},
	}, opts), nil
}

func (s pagedUploadStore) ListParts(context.Context, string) ([]storage.PartInfo, error) {
	return []storage.PartInfo{{PartNumber: 1, Size: 3}}, nil
}

func TestMultipartMarkerQuota(t *testing.T) {
	store := pagedUploadStore{storage.NewMemoryStore()}
	if err := store.CreateBucket(t.Context(), "alpha"); err != nil {
		t.Fatal(err)
	}
	state, err := scanStoredUsage(t.Context(), Options{MaxBytes: 6, MaxObjects: 1, MaxMultipartUploads: 2}, store, store)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.multipart) != 2 || state.reservedBytes != 6 || state.reservedObjects != 1 {
		t.Fatalf("uploads=%d bytes=%d objects=%d", len(state.multipart), state.reservedBytes, state.reservedObjects)
	}
}
