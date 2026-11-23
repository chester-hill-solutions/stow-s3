package adapterbridge_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/chester-hill-solutions/stow-s3/internal/adapterbridge"
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow/persistence/directory"
)

func TestCopyUsesTheCapturedSourcesValidators(t *testing.T) {
	ctx := context.Background()
	backend, err := directory.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backend.Close() })
	store, err := adapterbridge.Bind(backend)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateBucket(ctx, "bucket"); err != nil {
		t.Fatal(err)
	}
	source, err := store.PutObject(ctx, "bucket", "source", strings.NewReader("bytes"), storage.PutOptions{})
	if err != nil {
		t.Fatal(err)
	}

	copyWith := func(options storage.CopyOptions) (*storage.ObjectMeta, error) {
		return store.CopyObjectCond(ctx, storage.CopyRequest{
			SourceBucket: "bucket", SourceKey: "source", DestBucket: "bucket", DestKey: "target", Options: options,
		})
	}
	before := source.LastModified.Add(-time.Minute).UTC().Format(http.TimeFormat)
	after := source.LastModified.Add(time.Minute).UTC().Format(http.TimeFormat)
	for _, options := range []storage.CopyOptions{
		{SourceIfUnmodifiedSince: before},
		{SourceIfModifiedSince: after},
		{SourceIfNoneMatch: `"other", W/"` + strings.Trim(source.ETag, `"`) + `"`},
	} {
		if _, err := copyWith(options); !errors.Is(err, storage.ErrPreconditionFailed) {
			t.Fatalf("copy with %+v: got %v, want precondition failure", options, err)
		}
	}
	if _, err := store.HeadObject(ctx, "bucket", "target"); !errors.Is(err, storage.ErrObjectNotFound) {
		t.Fatalf("head target after refused copies: got %v, want not found", err)
	}
	if _, err := copyWith(storage.CopyOptions{SourceIfModifiedSince: before, SourceIfUnmodifiedSince: after}); err != nil {
		t.Fatalf("copy with matching dates: %v", err)
	}
}
