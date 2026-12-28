package embedded

import (
	"context"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

type uploadListStore struct{ MultipartStore }

func (uploadListStore) ListMultipartUploads(context.Context, string) ([]MultipartUpload, error) {
	return []MultipartUpload{
		{Key: "a/z/item", UploadID: "item"},
		{Key: "a/key", UploadID: "a", Initiated: time.Unix(1, 0)},
		{Key: "a/key", UploadID: "z"},
	}, nil
}

func TestMultipartMarkerAdapter(t *testing.T) {
	adapter := multipartAdapter{multi: uploadListStore{}}
	page, err := adapter.ListMultipartUploads(t.Context(), "alpha", storage.MultipartListOptions{
		Prefix: "a/", Delimiter: "/", KeyMarker: "a/key", UploadIDMarker: "z", MaxUploads: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Uploads) != 1 || page.Uploads[0].UploadID != "a" || !page.IsTruncated || page.NextUploadIDMarker != "a" {
		t.Fatalf("unexpected page: %+v", page)
	}
	page, err = adapter.ListMultipartUploads(t.Context(), "alpha", storage.MultipartListOptions{KeyMarker: "a/key", UploadIDMarker: "removed"})
	if err != storage.ErrInvalidUploadMarker || page != nil {
		t.Fatalf("missing marker: %+v, %v", page, err)
	}
}
