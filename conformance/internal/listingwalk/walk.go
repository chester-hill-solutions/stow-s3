package listingwalk

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type walk struct {
	t      *testing.T
	client *s3.Client
	bucket string
}

func (w walk) create(key string) string {
	out, err := w.client.CreateMultipartUpload(w.t.Context(), &s3.CreateMultipartUploadInput{Bucket: &w.bucket, Key: &key})
	if err != nil {
		w.t.Fatal(err)
	}
	if aws.ToString(out.UploadId) == "" {
		w.t.Fatal("empty upload ID")
	}
	return *out.UploadId
}

func (w walk) abort(key, id string) {
	_, err := w.client.AbortMultipartUpload(w.t.Context(), &s3.AbortMultipartUploadInput{Bucket: &w.bucket, Key: &key, UploadId: &id})
	if err != nil {
		w.t.Fatal(err)
	}
}

func (w walk) list(input s3.ListMultipartUploadsInput) *s3.ListMultipartUploadsOutput {
	input.Bucket = &w.bucket
	out, err := w.client.ListMultipartUploads(w.t.Context(), &input)
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func Check(t *testing.T, client *s3.Client, bucket string, reopen func() *s3.Client) {
	w := walk{t, client, bucket}
	const key = "a/same"
	pending := map[string]bool{}
	for i := range 16 {
		if i == 8 {
			w.client = reopen()
		}
		pending[w.create(key)] = true
	}
	all := w.list(s3.ListMultipartUploadsInput{})
	if len(all.Uploads) != 16 || aws.ToBool(all.IsTruncated) {
		w.t.Fatal("expected 16 uploads after reopen")
	}
	var want []string
	for _, u := range all.Uploads {
		id := aws.ToString(u.UploadId)
		if !pending[id] || aws.ToString(u.Key) != key {
			w.t.Fatal("lost, duplicate or foreign ID")
		}
		delete(pending, id)
		want = append(want, id)
	}

	for range 4 {
		w.checkPages(key, want)
	}
	if len(w.list(s3.ListMultipartUploadsInput{KeyMarker: aws.String(key)}).Uploads) != 0 {
		w.t.Fatal("key-only marker included its own key")
	}
	w.checkRemoved(key, want)
	w.checkGroups()
	w.checkXMLMarkers()
	w.checkEncodedObjects()
}

func (w walk) checkEncodedObjects() {
	ctx := w.t.Context()
	keys := []string{"obj b", "obj!", "obj%20b", "obj&", "obj+z", "objz"}
	for _, key := range keys {
		if _, err := w.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &w.bucket, Key: &key}); err != nil {
			w.t.Fatal(err)
		}
	}
	in := s3.ListObjectsV2Input{
		Bucket: &w.bucket, Prefix: aws.String("obj"), MaxKeys: aws.Int32(1), EncodingType: types.EncodingTypeUrl,
	}
	for i, key := range keys {
		out, err := w.client.ListObjectsV2(ctx, &in)
		if err != nil {
			w.t.Fatal(err)
		}
		if len(out.Contents) != 1 || aws.ToString(out.ContinuationToken) != aws.ToString(in.ContinuationToken) {
			w.t.Fatalf("invalid page after %q: %+v", aws.ToString(in.ContinuationToken), out)
		}
		got, err := url.PathUnescape(aws.ToString(out.Contents[0].Key))
		if err != nil || got != key {
			w.t.Fatalf("page %d: got %q, want %q (err=%v)", i, got, key, err)
		}
		more := i+1 < len(keys)
		if aws.ToBool(out.IsTruncated) != more || (aws.ToString(out.NextContinuationToken) != "") != more {
			w.t.Fatalf("page %d: inconsistent truncation and continuation", i)
		}
		in.ContinuationToken = out.NextContinuationToken
	}
}

func (w walk) checkXMLMarkers() {
	for _, key := range []string{"q&<>/b", "q\rb"} {
		first, second := w.create(key), w.create(key)
		in := s3.ListMultipartUploadsInput{Prefix: aws.String("q"), MaxUploads: aws.Int32(1)}
		page := w.list(in)
		if !aws.ToBool(page.IsTruncated) || aws.ToString(page.NextKeyMarker) != key || len(page.Uploads) != 1 {
			w.t.Fatalf("key %q yielded marker %q", key, aws.ToString(page.NextKeyMarker))
		}
		in.KeyMarker, in.UploadIdMarker = page.NextKeyMarker, page.NextUploadIdMarker
		if aws.ToString(in.UploadIdMarker) == second {
			first, second = second, first
		}
		if aws.ToString(in.UploadIdMarker) != first || aws.ToString(page.Uploads[0].UploadId) != first {
			w.t.Fatal("marker did not identify the first upload")
		}
		tail := w.list(in)
		if aws.ToBool(tail.IsTruncated) || len(tail.Uploads) != 1 || aws.ToString(tail.Uploads[0].Key) != key ||
			aws.ToString(tail.Uploads[0].UploadId) != second {
			w.t.Fatalf("invalid second XML page for %q", key)
		}
		w.abort(key, first)
		w.abort(key, second)
	}
}

func (w walk) checkRemoved(key string, want []string) {
	removed := want[3]
	w.abort(key, removed)
	_, err := w.client.ListMultipartUploads(w.t.Context(), &s3.ListMultipartUploadsInput{
		Bucket: &w.bucket, KeyMarker: &key, UploadIdMarker: &removed,
	})
	var api smithy.APIError
	if !errors.As(err, &api) || api.ErrorCode() != "InvalidArgument" || !strings.Contains(api.ErrorMessage(), "restart") {
		w.t.Fatalf("absent marker must require restart: %v", err)
	}
	survivors := append(want[:3:3], want[4:]...)
	w.checkPages(key, survivors)
	for _, id := range survivors {
		w.abort(key, id)
	}
}

func (w walk) checkGroups() {
	first, second, last := w.create("a/z/item"), w.create("a/z/other"), w.create("a/zz")
	in := s3.ListMultipartUploadsInput{Prefix: aws.String("a/"), Delimiter: aws.String("/"), MaxUploads: aws.Int32(1)}
	group := w.list(in)
	if len(group.Uploads) != 0 || len(group.CommonPrefixes) != 1 || aws.ToString(group.CommonPrefixes[0].Prefix) != "a/z/" {
		w.t.Fatal("expected a/z/ as the only listing entry")
	}
	if !aws.ToBool(group.IsTruncated) || aws.ToString(group.NextKeyMarker) != "a/z/" || aws.ToString(group.NextUploadIdMarker) != "" {
		w.t.Fatal("invalid common prefix marker")
	}
	if aws.ToString(group.Prefix) != "a/" || aws.ToString(group.Delimiter) != "/" {
		w.t.Fatal("incorrect prefix or delimiter echo")
	}
	in.KeyMarker = group.NextKeyMarker
	tail := w.list(in)
	if len(tail.CommonPrefixes) != 0 || len(tail.Uploads) != 1 || aws.ToString(tail.Uploads[0].UploadId) != last || aws.ToBool(tail.IsTruncated) {
		w.t.Fatal("invalid page after common prefix")
	}
	w.abort("a/z/item", first)
	w.abort("a/z/other", second)
	w.abort("a/zz", last)
	empty := w.list(s3.ListMultipartUploadsInput{})
	if len(empty.Uploads) != 0 || aws.ToBool(empty.IsTruncated) {
		w.t.Fatal("nonempty page after cleanup")
	}
}

func (w walk) checkPages(key string, want []string) {
	for _, size := range []int32{1, 2, 3, 8} {
		in := s3.ListMultipartUploadsInput{MaxUploads: &size}
		for pos := 0; pos < len(want); {
			page := w.list(in)
			n := min(int(size), len(want)-pos)
			if len(page.Uploads) != n {
				w.t.Fatalf("size %d at %d: got %d, want %d", size, pos, len(page.Uploads), n)
			}
			for _, u := range page.Uploads {
				if aws.ToString(u.UploadId) != want[pos] {
					w.t.Fatalf("size %d diverged at %d", size, pos)
				}
				pos++
			}
			if aws.ToBool(page.IsTruncated) != (pos < len(want)) {
				w.t.Fatalf("size %d: wrong truncation at %d", size, pos)
			}
			if pos < len(want) {
				in.KeyMarker, in.UploadIdMarker = page.NextKeyMarker, page.NextUploadIdMarker
				if aws.ToString(in.KeyMarker) != key || aws.ToString(in.UploadIdMarker) != want[pos-1] {
					w.t.Fatal("cursor did not identify last upload")
				}
			}
		}
	}
}
