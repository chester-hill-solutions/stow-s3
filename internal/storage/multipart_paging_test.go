package storage

import (
	"testing"
	"time"
)

func TestMultipartMarkerPosition(t *testing.T) {
	uploads := []MultipartUpload{
		{Key: "same", UploadID: "legacy-z"},
		{Key: "same", UploadID: "legacy-c", Initiated: time.Unix(1, 0)},
		{Key: "same", UploadID: "legacy-a", Initiated: time.Unix(1, 0)},
		{Key: "tail", UploadID: "last"},
	}
	for _, tc := range []struct{ marker, want string }{
		{"legacy-z", "legacy-a"}, {"legacy-a", "legacy-c"}, {"legacy-c", "last"}, {"", "last"}, {"legacy-b", "legacy-z"},
	} {
		t.Run("after-"+tc.marker, func(t *testing.T) {
			page := PaginateMultipartUploads(uploads, MultipartListOptions{KeyMarker: "same", UploadIDMarker: tc.marker, MaxUploads: 1})
			if len(page.Uploads) != 1 || page.Uploads[0].UploadID != tc.want {
				t.Fatalf("want %s; got %+v", tc.want, page)
			}
		})
	}
}
