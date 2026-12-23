//go:build cgo && (darwin || linux)

// Package blood is the cgo bridge to the Blood implementation of stow's storage
// backend in blood/. The Blood library owns the object model, validation,
// checksums, multipart assembly and persistence; this package only marshals
// requests and maps the Blood error vocabulary onto internal/storage sentinels.
package blood

/*
#cgo CFLAGS: -I${SRCDIR}/../../../blood/target
#cgo darwin LDFLAGS: ${SRCDIR}/../../../blood/target/libstow_blood.a
#cgo linux LDFLAGS: ${SRCDIR}/../../../blood/target/libstow_blood.a -lpthread -ldl -lm
#include <stdint.h>
#include <stddef.h>
#include "stow_blood.h"

static uint64_t stow_go_open(const uint8_t *kind, size_t kind_len, const uint8_t *dir, size_t dir_len) {
	blood_thread_enter();
	return stow_blood_open(kind, kind_len, dir, dir_len);
}

static int64_t stow_go_call(uint64_t handle, const uint8_t *req, size_t req_len, uint8_t *out, size_t out_len) {
	blood_thread_enter();
	return stow_blood_call(handle, req, req_len, out, out_len);
}

static int64_t stow_go_call_body(uint64_t handle, const uint8_t *req, size_t req_len, const uint8_t *body, size_t body_len, uint8_t *out, size_t out_len) {
	blood_thread_enter();
	return stow_blood_call_body(handle, req, req_len, body, body_len, out, out_len);
}

static int64_t stow_go_get_object(uint64_t handle, const uint8_t *req, size_t req_len, uint8_t *out, size_t out_len) {
	blood_thread_enter();
	return stow_blood_get_object(handle, req, req_len, out, out_len);
}

static int64_t stow_go_get_object_range(uint64_t handle, const uint8_t *req, size_t req_len, uint8_t *out, size_t out_len) {
	blood_thread_enter();
	return stow_blood_get_object_range(handle, req, req_len, out, out_len);
}

static int32_t stow_go_close(uint64_t handle) {
	blood_thread_enter();
	return stow_blood_close(handle);
}
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"
	"unsafe"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

// Store is a storage.Store backed by the Blood library.
type Store struct {
	mu           sync.Mutex
	handle       uint64
	closed       bool
	durableSaves bool
}

var (
	_ storage.Store                  = (*Store)(nil)
	_ storage.MultipartStore         = (*Store)(nil)
	_ storage.ConditionalCopyStore   = (*Store)(nil)
	_ storage.UsageRevisionStore     = (*Store)(nil)
	_ storage.PutChecksumStore       = (*Store)(nil)
	_ storage.ObjectUsageStore       = (*Store)(nil)
	_ storage.MultipartChecksumStore = (*Store)(nil)
	_ storage.StagedWriteStore       = (*Store)(nil)
)

// Available reports whether this build links the Blood backend.
func Available() bool { return true }

// IsStore reports whether store is a Blood-backed store.
func IsStore(store any) bool {
	_, ok := store.(*Store)
	return ok
}

// NewMemoryStore opens an in-memory Blood store.
func NewMemoryStore() (*Store, error) {
	return New("memory", "")
}

// NewFilesystemStore opens a filesystem-backed Blood store rooted at dir.
func NewFilesystemStore(dir string) (*Store, error) {
	return New("filesystem", dir)
}

// New opens a Blood store of the given kind ("memory" or "filesystem").
func New(kind, dir string) (*Store, error) {
	kindBytes := []byte(kind)
	dirBytes := []byte(dir)
	var kindPtr, dirPtr *C.uint8_t
	if len(kindBytes) > 0 {
		kindPtr = (*C.uint8_t)(unsafe.Pointer(&kindBytes[0]))
	}
	if len(dirBytes) > 0 {
		dirPtr = (*C.uint8_t)(unsafe.Pointer(&dirBytes[0]))
	}
	handle := uint64(C.stow_go_open(kindPtr, C.size_t(len(kindBytes)), dirPtr, C.size_t(len(dirBytes))))
	if handle == 0 {
		return nil, fmt.Errorf("blood: open %s store failed: %s", kind, lastTrap())
	}
	return &Store{handle: handle, durableSaves: kind == "filesystem"}, nil
}

func lastTrap() string {
	code := int32(C.blood_cdylib_last_trap())
	if code == 0 {
		return "no trap"
	}
	msg := C.GoString(C.blood_last_trap_msg())
	return fmt.Sprintf("trap %d: %s", code, msg)
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if C.stow_go_close(C.uint64_t(s.handle)) != 0 {
		return fmt.Errorf("blood: close store failed: %s", lastTrap())
	}
	return nil
}

type envelope struct {
	OK      bool            `json:"ok"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	Deleted []string        `json:"deleted"`
	Data    json.RawMessage `json:"data"`
}

type bloodError struct {
	code    string
	message string
	deleted []string
}

func (e *bloodError) Error() string {
	if e.message != "" {
		return e.message
	}
	return e.code
}

func (e *bloodError) Is(target error) bool {
	return target == sentinelFor(e.code)
}

func sentinelFor(code string) error {
	switch code {
	case "BucketNotFound":
		return storage.ErrBucketNotFound
	case "InvalidBucketName":
		return storage.ErrInvalidBucketName
	case "BucketExists":
		return storage.ErrBucketExists
	case "ObjectNotFound":
		return storage.ErrObjectNotFound
	case "InvalidKey":
		return storage.ErrInvalidKey
	case "InvalidUpload":
		return storage.ErrInvalidUpload
	case "InvalidPart":
		return storage.ErrInvalidPart
	case "ObjectUncertain":
		return storage.ErrObjectUncertain
	case "EntityTooSmall":
		return storage.ErrEntityTooSmall
	case "UploadNotFound":
		return storage.ErrUploadNotFound
	case "NoSuchUpload":
		return storage.ErrNoSuchUpload
	case "PreconditionFailed":
		return storage.ErrPreconditionFailed
	case "ChecksumMismatch":
		return storage.ErrChecksumMismatch
	case "MD5Mismatch":
		return storage.ErrMD5Mismatch
	case "BucketNotEmpty":
		return storage.ErrBucketNotEmpty
	case "MultipartUnsupported":
		return storage.ErrMultipartUnsupported
	case "WorkspaceFileUnsupported":
		return storage.ErrWorkspaceFileUnsupported
	case "WorkspaceFileTooLarge":
		return storage.ErrWorkspaceFileTooLarge
	case "ChecksumTypeUnsupported":
		return storage.ErrChecksumTypeUnsupported
	case "SaveConflict":
		return storage.ErrSaveConflict
	case "InvalidSaveRequest":
		return storage.ErrInvalidSaveRequest
	case "SaveRequestConflict":
		return storage.ErrSaveRequestConflict
	case "SaveRequestNotFound":
		return storage.ErrSaveRequestNotFound
	case "SaveRequestNotCommitted":
		return storage.ErrSaveRequestNotCommitted
	case "SaveRequestUnknown":
		return storage.ErrSaveRequestUnknown
	case "SaveRequestFull":
		return storage.ErrSaveRequestFull
	case "SaveRequestsUnsupported":
		return storage.ErrSaveRequestsUnsupported
	default:
		return nil
	}
}

func decodeEnvelope(response []byte) (json.RawMessage, error) {
	var env envelope
	if err := json.Unmarshal(response, &env); err != nil {
		return nil, fmt.Errorf("blood: decode response: %w", err)
	}
	if !env.OK {
		if env.Error == "" {
			return nil, errors.New("blood: backend error")
		}
		// Return the exact sentinel when no extra payload rides along: some
		// handlers compare the error by identity rather than errors.Is.
		if sentinel := sentinelFor(env.Error); sentinel != nil && env.Deleted == nil {
			return nil, sentinel
		}
		return nil, &bloodError{code: env.Error, message: env.Message, deleted: env.Deleted}
	}
	return env.Data, nil
}

func (s *Store) invokeLocked(req map[string]any, body []byte) (json.RawMessage, error) {
	if s.closed {
		return nil, errors.New("blood: store is closed")
	}
	if body != nil {
		req["body_raw"] = true
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("blood: encode request: %w", err)
	}
	out := make([]byte, 4096)
	for {
		var reqPtr *C.uint8_t
		if len(payload) > 0 {
			reqPtr = (*C.uint8_t)(unsafe.Pointer(&payload[0]))
		}
		var bodyPtr *C.uint8_t
		if len(body) > 0 {
			bodyPtr = (*C.uint8_t)(unsafe.Pointer(&body[0]))
		}
		var n int64
		if body != nil {
			n = int64(C.stow_go_call_body(C.uint64_t(s.handle), reqPtr, C.size_t(len(payload)), bodyPtr, C.size_t(len(body)), (*C.uint8_t)(unsafe.Pointer(&out[0])), C.size_t(len(out))))
		} else {
			n = int64(C.stow_go_call(C.uint64_t(s.handle), reqPtr, C.size_t(len(payload)), (*C.uint8_t)(unsafe.Pointer(&out[0])), C.size_t(len(out))))
		}
		if n < 0 {
			return nil, fmt.Errorf("blood: call failed (%d): %s", n, lastTrap())
		}
		if n > int64(len(out)) {
			out = make([]byte, n)
			continue
		}
		response := out[:n]
		if trap := int32(C.blood_cdylib_last_trap()); trap != 0 {
			return nil, fmt.Errorf("blood: call trapped: %s", lastTrap())
		}
		return decodeEnvelope(response)
	}
}

func (s *Store) callLocked(req map[string]any) (json.RawMessage, error) {
	return s.invokeLocked(req, nil)
}

func (s *Store) call(req map[string]any) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callLocked(req)
}

func (s *Store) callBody(req map[string]any, body []byte) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.invokeLocked(req, body)
}

type sizeHinter interface{ ReadSize() int64 }

// readBody reads a request body, using an exact allocation when the caller
// advertises its size. This keeps streaming writes within a bounded multiple of
// the payload size instead of growing through io.ReadAll.
func readBody(body io.Reader) ([]byte, error) {
	if body == nil {
		return []byte{}, nil
	}
	if owned, ok := body.(interface{ TakeBytes() ([]byte, error) }); ok {
		return owned.TakeBytes()
	}
	if hint, ok := body.(sizeHinter); ok {
		n := hint.ReadSize()
		if n >= 0 {
			data := make([]byte, n)
			if _, err := io.ReadFull(body, data); err != nil {
				return nil, err
			}
			var extra [1]byte
			got, err := body.Read(extra[:])
			if got > 0 {
				return nil, errors.New("blood: stream exceeds declared size")
			}
			if err != nil && err != io.EOF {
				return nil, err
			}
			return data, nil
		}
	}
	return io.ReadAll(body)
}

type bytesReadCloser struct {
	*bytes.Reader
	data []byte
}

func (*bytesReadCloser) Close() error { return nil }

// TakeBytes hands the already-allocated body to the runtime without a second copy.
func (r *bytesReadCloser) TakeBytes() ([]byte, error) { return r.data, nil }

func encodeMeta(metadata map[string]string) [][]string {
	if len(metadata) == 0 {
		return [][]string{}
	}
	keys := make([]string, 0, len(metadata))
	for k := range metadata {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([][]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, []string{k, metadata[k]})
	}
	return pairs
}

func decodeMeta(pairs [][]string) map[string]string {
	if len(pairs) == 0 {
		return nil
	}
	out := make(map[string]string, len(pairs))
	for _, pair := range pairs {
		if len(pair) == 2 {
			out[pair[0]] = pair[1]
		}
	}
	return out
}

type wireMeta struct {
	Bucket            string     `json:"bucket"`
	Key               string     `json:"key"`
	VersionID         string     `json:"version_id"`
	Size              int64      `json:"size"`
	ETag              string     `json:"etag"`
	ContentType       string     `json:"content_type"`
	LastModified      string     `json:"last_modified"`
	Metadata          [][]string `json:"metadata"`
	ChecksumAlgorithm string     `json:"checksum_algorithm"`
	ChecksumValue     string     `json:"checksum_value"`
}

func parseTime(text string) time.Time {
	if text == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t, _ = time.Parse(time.RFC3339, text)
	}
	return t.UTC()
}

func (m wireMeta) toStorage() storage.ObjectMeta {
	return storage.ObjectMeta{
		Bucket:            m.Bucket,
		Key:               m.Key,
		VersionID:         m.VersionID,
		Size:              m.Size,
		ETag:              m.ETag,
		ContentType:       m.ContentType,
		LastModified:      parseTime(m.LastModified),
		Metadata:          decodeMeta(m.Metadata),
		ChecksumAlgorithm: m.ChecksumAlgorithm,
		ChecksumValue:     m.ChecksumValue,
	}
}

type wirePart struct {
	PartNumber   int    `json:"part_number"`
	ETag         string `json:"etag"`
	Size         int64  `json:"size"`
	LastModified string `json:"last_modified"`
}

func (p wirePart) toStorage() storage.PartInfo {
	return storage.PartInfo{
		PartNumber:   p.PartNumber,
		ETag:         p.ETag,
		Size:         p.Size,
		LastModified: parseTime(p.LastModified),
	}
}

type wireUpload struct {
	UploadID          string     `json:"upload_id"`
	Bucket            string     `json:"bucket"`
	Key               string     `json:"key"`
	Initiated         string     `json:"initiated"`
	ContentType       string     `json:"content_type"`
	Metadata          [][]string `json:"metadata"`
	ChecksumAlgorithm string     `json:"checksum_algorithm"`
	ChecksumValue     string     `json:"checksum_value"`
}

func (u wireUpload) toStorage() storage.MultipartUpload {
	return storage.MultipartUpload{
		UploadID:  u.UploadID,
		Bucket:    u.Bucket,
		Key:       u.Key,
		Initiated: parseTime(u.Initiated),
		Options: storage.MultipartOptions{
			ContentType:       u.ContentType,
			Metadata:          decodeMeta(u.Metadata),
			ChecksumAlgorithm: u.ChecksumAlgorithm,
			ChecksumValue:     u.ChecksumValue,
		},
	}
}

func b64Key(key string) string {
	return base64.StdEncoding.EncodeToString([]byte(key))
}

func b64Keys(keys []string) []string {
	out := make([]string, len(keys))
	for i, key := range keys {
		out[i] = b64Key(key)
	}
	return out
}

func (s *Store) CreateBucket(_ context.Context, name string) error {
	_, err := s.call(map[string]any{"op": "create_bucket", "bucket": name})
	return err
}

func (s *Store) DeleteBucket(_ context.Context, name string) error {
	_, err := s.call(map[string]any{"op": "delete_bucket", "bucket": name})
	return err
}

func (s *Store) HeadBucket(_ context.Context, name string) (*storage.BucketInfo, error) {
	data, err := s.call(map[string]any{"op": "head_bucket", "bucket": name})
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
	data, err := s.call(map[string]any{"op": "list_buckets"})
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

func (s *Store) requestRawLocked(req map[string]any, ranged bool) (*storage.ObjectMeta, []byte, error) {
	if s.closed {
		return nil, nil, errors.New("blood: store is closed")
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, nil, fmt.Errorf("blood: encode request: %w", err)
	}
	var reqPtr *C.uint8_t
	if len(payload) > 0 {
		reqPtr = (*C.uint8_t)(unsafe.Pointer(&payload[0]))
	}
	out := make([]byte, 4096)
	for {
		var n int64
		if ranged {
			n = int64(C.stow_go_get_object_range(C.uint64_t(s.handle), reqPtr, C.size_t(len(payload)), (*C.uint8_t)(unsafe.Pointer(&out[0])), C.size_t(len(out))))
		} else {
			n = int64(C.stow_go_get_object(C.uint64_t(s.handle), reqPtr, C.size_t(len(payload)), (*C.uint8_t)(unsafe.Pointer(&out[0])), C.size_t(len(out))))
		}
		if n < 0 {
			return nil, nil, fmt.Errorf("blood: get failed (%d): %s", n, lastTrap())
		}
		if n > int64(len(out)) {
			out = make([]byte, n)
			continue
		}
		if trap := int32(C.blood_cdylib_last_trap()); trap != 0 {
			return nil, nil, fmt.Errorf("blood: get trapped: %s", lastTrap())
		}
		response := out[:n]
		nl := len(response)
		for i, b := range response {
			if b == '\n' {
				nl = i
				break
			}
		}
		data, err := decodeEnvelope(response[:nl])
		if err != nil {
			return nil, nil, err
		}
		var resp struct {
			Meta    wireMeta `json:"meta"`
			BodyLen int      `json:"body_len"`
		}
		if err := json.Unmarshal(data, &resp); err != nil {
			return nil, nil, fmt.Errorf("blood: decode get_object: %w", err)
		}
		meta := resp.Meta.toStorage()
		bodyStart := nl + 1
		if nl >= len(response) || bodyStart+resp.BodyLen > len(response) {
			return &meta, []byte{}, nil
		}
		return &meta, response[bodyStart : bodyStart+resp.BodyLen], nil
	}
}

func (s *Store) getRawLocked(bucket, key string) (*storage.ObjectMeta, []byte, error) {
	return s.requestRawLocked(map[string]any{"op": "get_object", "bucket": bucket, "key_b64": b64Key(key)}, false)
}

func (s *Store) getRawRangeLocked(bucket, key string, offset, length int64) (*storage.ObjectMeta, []byte, error) {
	if offset < 0 || length < 0 {
		return nil, nil, fmt.Errorf("blood: negative object range")
	}
	return s.requestRawLocked(map[string]any{
		"op": "get_object_range", "bucket": bucket, "key_b64": b64Key(key),
		"offset": uint64(offset), "length": uint64(length),
	}, true)
}

// OpenObjectRange reads only the requested byte span from the Blood store.
func (s *Store) OpenObjectRange(_ context.Context, bucket, key string, span storage.ObjectRange) (io.ReadCloser, *storage.ObjectMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	meta, data, err := s.getRawRangeLocked(bucket, key, span.Offset, span.Length)
	if err != nil {
		return nil, nil, err
	}
	return &bytesReadCloser{Reader: bytes.NewReader(data), data: data}, meta, nil
}

func (s *Store) PutObject(_ context.Context, bucket, key string, body io.Reader, opts storage.PutOptions) (*storage.ObjectMeta, error) {
	// Refuse an impossible request before consuming its body, matching the
	// storage contract that a missing bucket is knowable from the request alone.
	if _, err := s.call(map[string]any{"op": "put_precheck", "bucket": bucket, "key_b64": b64Key(key)}); err != nil {
		return nil, err
	}
	if body == nil {
		body = bytes.NewReader(nil)
	}
	data, err := readBody(body)
	if err != nil {
		return nil, err
	}
	return s.putData(bucket, key, data, opts)
}

// stagedObject is an object whose body has been read and whose publication is
// deferred until Commit. Implementing StagedWriteStore lets the runtime release
// its lock while a streaming body (which may itself be a runtime object stream) is
// read, avoiding a lock inversion on copies with metadata replacement.
type stagedObject struct {
	store  *Store
	bucket string
	key    string
	data   []byte
	opts   storage.PutOptions
}

func (p *stagedObject) Commit(_ context.Context) (*storage.ObjectMeta, error) {
	return p.store.putData(p.bucket, p.key, p.data, p.opts)
}

func (p *stagedObject) Abort(context.Context) error { return nil }

// StageObject validates the target and reads the body before publication, outside
// any runtime lock held for streaming writes.
func (s *Store) StageObject(_ context.Context, bucket, key string, body io.Reader, opts storage.PutOptions) (storage.StagedObject, error) {
	if _, err := s.call(map[string]any{"op": "put_precheck", "bucket": bucket, "key_b64": b64Key(key)}); err != nil {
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

func putRequest(op, bucket, key string, opts storage.PutOptions) map[string]any {
	guardPresent := opts.Guard != nil
	guardAbsent := false
	guardFingerprint := ""
	if opts.Guard != nil {
		guardAbsent = opts.Guard.Absent
		guardFingerprint = hex.EncodeToString(opts.Guard.Fingerprint[:])
	}
	return map[string]any{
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

func (s *Store) putData(bucket, key string, data []byte, opts storage.PutOptions) (*storage.ObjectMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	response, err := s.invokeLocked(putRequest("put_object", bucket, key, opts), data)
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

func (s *Store) GetObject(_ context.Context, bucket, key string) (io.ReadCloser, *storage.ObjectMeta, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	meta, data, err := s.getRawLocked(bucket, key)
	if err != nil {
		return nil, nil, err
	}
	return &bytesReadCloser{Reader: bytes.NewReader(data), data: data}, meta, nil
}

func (s *Store) HeadObject(_ context.Context, bucket, key string) (*storage.ObjectMeta, error) {
	data, err := s.call(map[string]any{"op": "head_object", "bucket": bucket, "key_b64": b64Key(key)})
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
	_, err := s.call(map[string]any{"op": "delete_object", "bucket": bucket, "key_b64": b64Key(key)})
	return err
}

func (s *Store) DeleteObjects(_ context.Context, bucket string, keys []string) ([]string, error) {
	return s.deleteObjectsRaw(bucket, keys)
}

func (s *Store) deleteObjectsRaw(bucket string, keys []string) ([]string, error) {
	data, err := s.call(map[string]any{"op": "delete_objects", "bucket": bucket, "keys_b64": b64Keys(keys)})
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
	data, err := s.call(map[string]any{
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
	data, err := s.call(map[string]any{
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

func (s *Store) CreateMultipartUpload(_ context.Context, bucket, key string, opts storage.MultipartOptions) (*storage.MultipartUpload, error) {
	data, err := s.call(map[string]any{
		"op":                 "create_multipart",
		"bucket":             bucket,
		"key_b64":            b64Key(key),
		"content_type":       opts.ContentType,
		"metadata":           encodeMeta(opts.Metadata),
		"checksum_algorithm": opts.ChecksumAlgorithm,
		"checksum_value":     opts.ChecksumValue,
	})
	if err != nil {
		return nil, err
	}
	var upload wireUpload
	if err := json.Unmarshal(data, &upload); err != nil {
		return nil, fmt.Errorf("blood: decode create_multipart: %w", err)
	}
	converted := upload.toStorage()
	return &converted, nil
}

func (s *Store) GetMultipartUpload(_ context.Context, uploadID string) (*storage.MultipartUpload, error) {
	data, err := s.call(map[string]any{"op": "get_multipart", "upload_id": uploadID})
	if err != nil {
		return nil, err
	}
	var upload wireUpload
	if err := json.Unmarshal(data, &upload); err != nil {
		return nil, fmt.Errorf("blood: decode get_multipart: %w", err)
	}
	converted := upload.toStorage()
	return &converted, nil
}

func (s *Store) UploadPart(_ context.Context, uploadID string, partNumber int, body io.Reader) (*storage.PartInfo, error) {
	if body == nil {
		body = bytes.NewReader(nil)
	}
	payload, err := readBody(body)
	if err != nil {
		return nil, err
	}
	data, err := s.callBody(map[string]any{
		"op":          "upload_part",
		"upload_id":   uploadID,
		"part_number": partNumber,
	}, payload)
	if err != nil {
		return nil, err
	}
	var part wirePart
	if err := json.Unmarshal(data, &part); err != nil {
		return nil, fmt.Errorf("blood: decode upload_part: %w", err)
	}
	converted := part.toStorage()
	return &converted, nil
}

func (s *Store) CompleteMultipartUpload(_ context.Context, uploadID string, parts []storage.PartInfo) (*storage.ObjectMeta, error) {
	return s.completeMultipart(uploadID, parts, storage.CompletionClaim{})
}

func (s *Store) CompleteMultipartUploadWithChecksum(_ context.Context, uploadID string, parts []storage.PartInfo, claim storage.CompletionClaim) (*storage.ObjectMeta, error) {
	return s.completeMultipart(uploadID, parts, claim)
}

func (s *Store) completeMultipart(uploadID string, parts []storage.PartInfo, claim storage.CompletionClaim) (*storage.ObjectMeta, error) {
	wireParts := make([]map[string]any, 0, len(parts))
	for _, part := range parts {
		wireParts = append(wireParts, map[string]any{
			"part_number": part.PartNumber,
			"etag":        part.ETag,
		})
	}
	data, err := s.call(map[string]any{
		"op":              "complete_multipart",
		"upload_id":       uploadID,
		"parts":           wireParts,
		"claim_algorithm": claim.Algorithm,
		"claim_value":     claim.Value,
		"claim_type":      claim.Type,
	})
	if err != nil {
		return nil, err
	}
	var meta wireMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("blood: decode complete_multipart: %w", err)
	}
	converted := meta.toStorage()
	return &converted, nil
}

func (s *Store) AbortMultipartUpload(_ context.Context, uploadID string) error {
	_, err := s.call(map[string]any{"op": "abort_multipart", "upload_id": uploadID})
	return err
}

func (s *Store) ListParts(_ context.Context, uploadID string) ([]storage.PartInfo, error) {
	data, err := s.call(map[string]any{"op": "list_parts", "upload_id": uploadID})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Parts []wirePart `json:"parts"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("blood: decode list_parts: %w", err)
	}
	out := make([]storage.PartInfo, 0, len(resp.Parts))
	for _, part := range resp.Parts {
		out = append(out, part.toStorage())
	}
	return out, nil
}

// ListPartsPage is the paginated ListParts extension the runtime and S3 surface
// type-assert for.
func (s *Store) ListPartsPage(_ context.Context, uploadID string, opts storage.ListPartsOptions) (*storage.ListPartsResult, error) {
	data, err := s.call(map[string]any{
		"op":                 "list_parts_page",
		"upload_id":          uploadID,
		"part_number_marker": opts.PartNumberMarker,
		"max_parts":          opts.MaxParts,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Parts                []wirePart `json:"parts"`
		PartNumberMarker     int        `json:"part_number_marker"`
		NextPartNumberMarker int        `json:"next_part_number_marker"`
		MaxParts             int        `json:"max_parts"`
		IsTruncated          bool       `json:"is_truncated"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("blood: decode list_parts_page: %w", err)
	}
	result := &storage.ListPartsResult{
		Parts:                make([]storage.PartInfo, 0, len(resp.Parts)),
		PartNumberMarker:     resp.PartNumberMarker,
		NextPartNumberMarker: resp.NextPartNumberMarker,
		MaxParts:             resp.MaxParts,
		IsTruncated:          resp.IsTruncated,
	}
	for _, part := range resp.Parts {
		result.Parts = append(result.Parts, part.toStorage())
	}
	return result, nil
}

func (s *Store) ValidateMultipartUpload(_ context.Context, uploadID, bucket, key string) error {
	_, err := s.call(map[string]any{
		"op":        "validate_multipart",
		"upload_id": uploadID,
		"bucket":    bucket,
		"key_b64":   b64Key(key),
	})
	return err
}

func (s *Store) ListMultipartUploads(_ context.Context, bucket string, opts storage.MultipartListOptions) (*storage.MultipartListResult, error) {
	data, err := s.call(map[string]any{
		"op":               "list_multipart_uploads",
		"bucket":           bucket,
		"prefix":           opts.Prefix,
		"delimiter":        opts.Delimiter,
		"key_marker":       opts.KeyMarker,
		"upload_id_marker": opts.UploadIDMarker,
		"max_uploads":      opts.MaxUploads,
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Uploads            []wireUpload `json:"uploads"`
		Prefix             string       `json:"prefix"`
		Delimiter          string       `json:"delimiter"`
		KeyMarker          string       `json:"key_marker"`
		UploadIDMarker     string       `json:"upload_id_marker"`
		NextKeyMarker      string       `json:"next_key_marker"`
		NextUploadIDMarker string       `json:"next_upload_id_marker"`
		MaxUploads         int          `json:"max_uploads"`
		IsTruncated        bool         `json:"is_truncated"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("blood: decode list_multipart_uploads: %w", err)
	}
	result := &storage.MultipartListResult{
		Prefix:             resp.Prefix,
		Delimiter:          resp.Delimiter,
		KeyMarker:          resp.KeyMarker,
		UploadIDMarker:     resp.UploadIDMarker,
		NextKeyMarker:      resp.NextKeyMarker,
		NextUploadIDMarker: resp.NextUploadIDMarker,
		MaxUploads:         resp.MaxUploads,
		IsTruncated:        resp.IsTruncated,
		Uploads:            make([]storage.MultipartUpload, 0, len(resp.Uploads)),
	}
	for _, upload := range resp.Uploads {
		result.Uploads = append(result.Uploads, upload.toStorage())
	}
	return result, nil
}

func (s *Store) UsageRevision(_ context.Context) (uint64, error) {
	data, err := s.call(map[string]any{"op": "usage_revision"})
	if err != nil {
		return 0, err
	}
	var resp struct {
		Revision uint64 `json:"revision"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return 0, fmt.Errorf("blood: decode usage_revision: %w", err)
	}
	return resp.Revision, nil
}

func (s *Store) ScanObjectUsage(_ context.Context, bucket string) (storage.ObjectUsage, error) {
	data, err := s.call(map[string]any{"op": "scan_object_usage", "bucket": bucket})
	if err != nil {
		return storage.ObjectUsage{}, err
	}
	var resp struct {
		Bytes   int64 `json:"bytes"`
		Objects int64 `json:"objects"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return storage.ObjectUsage{}, fmt.Errorf("blood: decode scan_object_usage: %w", err)
	}
	return storage.ObjectUsage{Bytes: resp.Bytes, Objects: resp.Objects}, nil
}

// SupportsDurableSaveRequests reports whether this store keeps durable save
// request receipts. The volatile memory store keeps an in-process journal but
// does not promise durability across processes.
func (s *Store) SupportsDurableSaveRequests() bool { return s.durableSaves }

type wireReceipt struct {
	Found    bool      `json:"found"`
	Outcome  string    `json:"outcome"`
	Replayed bool      `json:"replayed"`
	Meta     *wireMeta `json:"meta"`
	Error    string    `json:"error"`
}

func (r wireReceipt) toStorage() (storage.SaveReceipt, error) {
	receipt := storage.SaveReceipt{Outcome: r.Outcome, Replayed: r.Replayed}
	if r.Meta != nil {
		meta := r.Meta.toStorage()
		receipt.Meta = &meta
	}
	var err error
	if r.Error != "" {
		if sentinel := sentinelFor(r.Error); sentinel != nil {
			err = sentinel
		} else {
			err = &bloodError{code: r.Error, message: r.Error}
		}
	}
	return receipt, err
}

// ReplaySaveRequest reports whether the Blood store already holds a receipt for
// this request key and meaning.
func (s *Store) ReplaySaveRequest(_ context.Context, bucket, key string, data []byte, opts storage.PutOptions) (storage.SaveReceipt, bool, error) {
	response, err := s.callBody(putRequest("replay_save_request", bucket, key, opts), data)
	if err != nil {
		return storage.SaveReceipt{}, false, err
	}
	var receipt wireReceipt
	if err := json.Unmarshal(response, &receipt); err != nil {
		return storage.SaveReceipt{}, false, fmt.Errorf("blood: decode replay_save_request: %w", err)
	}
	converted, receiptErr := receipt.toStorage()
	return converted, receipt.Found, receiptErr
}

// ResolveSaveRequest looks up a retained save request by request key.
func (s *Store) ResolveSaveRequest(_ context.Context, bucket, key, requestKey string) (storage.SaveReceipt, error) {
	response, err := s.call(map[string]any{
		"op":          "resolve_save_request",
		"bucket":      bucket,
		"key_b64":     b64Key(key),
		"request_key": requestKey,
	})
	if err != nil {
		return storage.SaveReceipt{}, err
	}
	var receipt wireReceipt
	if err := json.Unmarshal(response, &receipt); err != nil {
		return storage.SaveReceipt{}, fmt.Errorf("blood: decode resolve_save_request: %w", err)
	}
	converted, receiptErr := receipt.toStorage()
	return converted, receiptErr
}

func (*Store) ComputesPutChecksums() bool { return true }

func (*Store) SupportsGuardedWrites() bool { return true }
