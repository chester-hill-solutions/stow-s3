//go:build cgo && (darwin || linux)

package blood

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func (s *Store) CreateBucket(_ context.Context, name string) error {
	_, err := s.call(map[string]interface{}{"op": "create_bucket", "bucket": name})
	return err
}

func (s *Store) DeleteBucket(_ context.Context, name string) error {
	_, err := s.call(map[string]interface{}{"op": "delete_bucket", "bucket": name})
	return err
}

func (s *Store) HeadBucket(_ context.Context, name string) (*storage.BucketInfo, error) {
	data, err := s.call(map[string]interface{}{"op": "head_bucket", "bucket": name})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Name    string `json:"name"`
		Created string `json:"created"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("blood: decode head_bucket: %w", err)
	}
	return &storage.BucketInfo{Name: resp.Name, CreationDate: parseTime(resp.Created)}, nil
}

func (s *Store) ListBuckets(_ context.Context) ([]storage.BucketInfo, error) {
	data, err := s.call(map[string]interface{}{"op": "list_buckets"})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Buckets []struct {
			Name    string `json:"name"`
			Created string `json:"created"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("blood: decode list_buckets: %w", err)
	}
	out := make([]storage.BucketInfo, 0, len(resp.Buckets))
	for _, b := range resp.Buckets {
		out = append(out, storage.BucketInfo{Name: b.Name, CreationDate: parseTime(b.Created)})
	}
	return out, nil
}

func (s *Store) GetObject(ctx context.Context, bucket, key string) (io.ReadCloser, *storage.ObjectMeta, error) {
	return s.readObject(ctx, bucket, key, nil)
}

func (s *Store) OpenObjectRange(ctx context.Context, bucket, key string, span storage.ObjectRange) (io.ReadCloser, *storage.ObjectMeta, error) {
	if span.Offset < 0 || span.Length < 0 {
		return nil, nil, errors.New("blood: negative object range")
	}
	return s.readObject(ctx, bucket, key, &span)
}

func (s *Store) readObject(ctx context.Context, bucket, key string, span *storage.ObjectRange) (io.ReadCloser, *storage.ObjectMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, errors.New("blood: store is closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	response, err := s.rawObjectCall(bucket, key, span)
	if err != nil {
		return nil, nil, err
	}
	meta, data, err := decodeObjectReply(response, span)
	if err != nil {
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return &bytesReadCloser{Reader: bytes.NewReader(data), data: data}, meta, nil
}

func decodeObjectReply(response []byte, span *storage.ObjectRange) (*storage.ObjectMeta, []byte, error) {
	header, body, framed := bytes.Cut(response, []byte{'\n'})
	data, err := decodeEnvelope(header)
	if err != nil {
		return nil, nil, err
	}
	var resp struct {
		Meta    wireMeta `json:"meta"`
		BodyLen int      `json:"body_len"`
	}
	const missingLength = -1
	resp.Meta.Size, resp.BodyLen = missingLength, missingLength
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, nil, fmt.Errorf("blood: decode get_object: %w", err)
	}
	if !framed || resp.BodyLen != len(body) || resp.Meta.Size < 0 {
		return nil, nil, errors.New("blood: invalid object reply framing")
	}
	want := resp.Meta.Size
	if span != nil {
		want = min(span.Length, max(0, want-span.Offset))
	}
	if want != int64(len(body)) {
		return nil, nil, errors.New("blood: object reply size differs from selection")
	}
	meta := resp.Meta.toStorage()
	return &meta, body, nil
}

func (s *Store) PutObject(ctx context.Context, bucket, key string, body io.Reader, opts storage.PutOptions) (*storage.ObjectMeta, error) {
	pending, err := s.StageObject(ctx, bucket, key, body, opts)
	if err != nil {
		return nil, err
	}
	return pending.Commit(ctx)
}

type stagedObject struct {
	store  *Store
	bucket string
	key    string
	data   []byte
	opts   storage.PutOptions
}

func (p *stagedObject) Abort(context.Context) error { return nil }

func (s *Store) StageObject(ctx context.Context, bucket, key string, body io.Reader, opts storage.PutOptions) (storage.StagedObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := s.call(map[string]interface{}{"op": "put_precheck", "bucket": bucket, "key_b64": b64Key(key)}); err != nil {
		return nil, err
	}
	if body == nil {
		body = bytes.NewReader(nil)
	}
	data, err := readBody(body)
	if err != nil {
		return nil, err
	}
	return &stagedObject{store: s, bucket: bucket, key: key, data: data, opts: opts}, nil
}

func putRequest(op, bucket, key string, opts storage.PutOptions) map[string]interface{} {
	guardPresent := opts.Guard != nil
	guardAbsent := false
	guardFingerprint := ""
	if opts.Guard != nil {
		guardAbsent = opts.Guard.Absent
		guardFingerprint = hex.EncodeToString(opts.Guard.Fingerprint[:])
	}
	return map[string]interface{}{
		"op":                 op,
		"bucket":             bucket,
		"key_b64":            b64Key(key),
		"content_type":       opts.ContentType,
		"metadata":           encodeMeta(opts.Metadata),
		"checksum_algorithm": opts.ChecksumAlgorithm,
		"checksum_value":     opts.ChecksumValue,
		"compute_checksum":   opts.ComputeChecksum,
		"if_match":           opts.IfMatch,
		"if_none_match":      opts.IfNoneMatch,
		"guard_present":      guardPresent,
		"guard_absent":       guardAbsent,
		"guard_fingerprint":  guardFingerprint,
		"request_key":        opts.RequestKey,
	}
}

func (p *stagedObject) Commit(ctx context.Context) (*storage.ObjectMeta, error) {
	s := p.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	response, err := s.invokeLocked(putRequest("put_object", p.bucket, p.key, p.opts), p.data)
	if err != nil {
		return nil, err
	}
	var meta wireMeta
	if err := json.Unmarshal(response, &meta); err != nil {
		return nil, fmt.Errorf("blood: decode put_object: %w", err)
	}
	converted := meta.toStorage()
	return &converted, nil
}

func (s *Store) HeadObject(_ context.Context, bucket, key string) (*storage.ObjectMeta, error) {
	data, err := s.call(map[string]interface{}{"op": "head_object", "bucket": bucket, "key_b64": b64Key(key)})
	if err != nil {
		return nil, err
	}
	var meta wireMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("blood: decode head_object: %w", err)
	}
	converted := meta.toStorage()
	return &converted, nil
}

func (s *Store) DeleteObject(_ context.Context, bucket, key string) error {
	_, err := s.call(map[string]interface{}{"op": "delete_object", "bucket": bucket, "key_b64": b64Key(key)})
	return err
}

func (s *Store) DeleteObjects(_ context.Context, bucket string, keys []string) ([]string, error) {
	return s.deleteObjectsRaw(bucket, keys)
}

func (s *Store) deleteObjectsRaw(bucket string, keys []string) ([]string, error) {
	data, err := s.call(map[string]interface{}{"op": "delete_objects", "bucket": bucket, "keys_b64": b64Keys(keys)})
	if err != nil {
		var be *bloodError
		if errors.As(err, &be) && be.deleted != nil {
			return be.deleted, err
		}
		return nil, err
	}
	var resp struct {
		Deleted []string `json:"deleted"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("blood: decode delete_objects: %w", err)
	}
	return resp.Deleted, nil
}

func (s *Store) CopyObject(_ context.Context, srcBucket, srcKey, dstBucket, dstKey string) (*storage.ObjectMeta, error) {
	return s.CopyObjectCond(context.Background(), storage.CopyRequest{
		SourceBucket: srcBucket,
		SourceKey:    srcKey,
		DestBucket:   dstBucket,
		DestKey:      dstKey,
	})
}

func (s *Store) CopyObjectCond(_ context.Context, req storage.CopyRequest) (*storage.ObjectMeta, error) {
	data, err := s.call(map[string]interface{}{
		"op":                         "copy_object",
		"source_bucket":              req.SourceBucket,
		"source_key_b64":             b64Key(req.SourceKey),
		"dest_bucket":                req.DestBucket,
		"dest_key_b64":               b64Key(req.DestKey),
		"source_if_match":            req.Options.SourceIfMatch,
		"source_if_none_match":       req.Options.SourceIfNoneMatch,
		"source_if_modified_since":   req.Options.SourceIfModifiedSince,
		"source_if_unmodified_since": req.Options.SourceIfUnmodifiedSince,
	})
	if err != nil {
		return nil, err
	}
	var meta wireMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("blood: decode copy_object: %w", err)
	}
	converted := meta.toStorage()
	return &converted, nil
}

func (s *Store) ListObjectsV2(_ context.Context, bucket string, opts storage.ListOptions) (*storage.ListResult, error) {
	data, err := s.call(map[string]interface{}{
		"op":                 "list_objects_v2",
		"bucket":             bucket,
		"prefix":             opts.Prefix,
		"delimiter":          opts.Delimiter,
		"continuation_token": opts.ContinuationToken,
		"max_keys":           opts.MaxKeys,
		"start_after":        opts.StartAfter,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Objects               []wireMeta `json:"objects"`
		CommonPrefixes        []string   `json:"common_prefixes"`
		IsTruncated           bool       `json:"is_truncated"`
		ContinuationToken     string     `json:"continuation_token"`
		NextContinuationToken string     `json:"next_continuation_token"`
		KeyCount              int        `json:"key_count"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("blood: decode list_objects_v2: %w", err)
	}
	result := &storage.ListResult{
		Objects:               make([]storage.ObjectMeta, 0, len(resp.Objects)),
		CommonPrefixes:        resp.CommonPrefixes,
		IsTruncated:           resp.IsTruncated,
		ContinuationToken:     resp.ContinuationToken,
		NextContinuationToken: resp.NextContinuationToken,
		KeyCount:              resp.KeyCount,
	}
	for _, item := range resp.Objects {
		result.Objects = append(result.Objects, item.toStorage())
	}
	return result, nil
}
