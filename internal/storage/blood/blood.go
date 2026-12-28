//go:build cgo && (darwin || linux)

package blood

/*
#cgo CFLAGS: -I${SRCDIR}/../../../blood/target
#cgo darwin LDFLAGS: ${SRCDIR}/../../../blood/target/libstow_blood.a
#cgo linux LDFLAGS: ${SRCDIR}/../../../blood/target/libstow_blood.a -lpthread -ldl -lm
#include "bridge.h"
*/
import "C"

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"sync"
	"time"
	"unsafe"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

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

func Available() bool { return true }

func IsStore(store interface{}) bool {
	_, ok := store.(*Store)
	return ok
}

func NewMemoryStore() (*Store, error) {
	return New("memory", "")
}

func NewFilesystemStore(dir string) (*Store, error) {
	return New("filesystem", dir)
}

func ptr(b []byte) *C.uint8_t { return (*C.uint8_t)(unsafe.Pointer(unsafe.SliceData(b))) }

func New(kind, dir string) (*Store, error) {
	k, d := []byte(kind), []byte(dir)
	r := C.stow_go_open(ptr(k), C.size_t(len(k)), ptr(d), C.size_t(len(d)))
	if r.handle == 0 {
		return nil, fmt.Errorf("blood: open %s store failed: %s", kind, C.GoString(&r.detail[0]))
	}
	return &Store{handle: uint64(r.handle), durableSaves: kind == "filesystem"}, nil
}

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	_, err := s.invoke(C.STOW_CLOSE, nil, nil, nil)
	return err
}

type dispatchRefusal string

func (e dispatchRefusal) Error() string             { return string(e) }
func (dispatchRefusal) MutationNotDispatched() bool { return true }

const (
	jsonOperation    = C.STOW_JSON
	errReplyBusy     = dispatchRefusal("blood: temporary retained reply slot exhaustion; request not dispatched")
	errReplyCapacity = dispatchRefusal("blood: insufficient caller capacity for mutation; request not dispatched")
	errReplyLegacy   = dispatchRefusal("blood: older library refused control size or slot reservation; request not dispatched")
)

func (s *Store) invoke(op C.enum_stow_op, req, body, out []byte) (int64, error) {
	r := C.stow_go_invoke(op, C.uint64_t(s.handle), ptr(req), C.size_t(len(req)), ptr(body), C.size_t(len(body)), ptr(out), C.size_t(len(out)))
	if len(out) >= 4096 && r.status < -C.int64_t(len(out)) && op != C.STOW_TAKE {
		return int64(r.status), nil
	}
	if r.status >= 0 {
		return int64(r.status), nil
	}
	return 0, s.nativeError(op, int64(r.status), C.GoString(&r.detail[0]))
}

func (s *Store) nativeError(op C.enum_stow_op, status int64, detail string) error {
	switch status {
	case -8:
		s.closed = true
		return fmt.Errorf("blood: native handle retired after %s; verify outcome before retrying", detail)
	case -9:
		s.closed = true
		return fmt.Errorf("blood: native handle unusable after %s; cleanup unconfirmed", detail)
	}
	if detail == "" && op != C.STOW_TAKE && op != C.STOW_CLOSE {
		switch status {
		case -4:
			return errReplyBusy
		case -5:
			detail = "reply exceeded planned capacity; outcome uncertain"
		case -6:
			return errReplyCapacity
		case -7:
			return errReplyLegacy
		}
	}
	if detail == "" {
		detail = "invalid handle or missing result"
	}
	return fmt.Errorf("blood: native operation failed (%d): %s", status, detail)
}

// Recover only from invalid slice lengths. Heap exhaustion remains fatal.
func replyBuffer(n int64) (buf []byte) {
	if n <= 0 || int64(int(n)) != n {
		return nil
	}
	defer func() {
		if recover() != nil {
			buf = nil
		}
	}()
	return make([]byte, n)
}

func (s *Store) receive(op C.enum_stow_op, req, body []byte) ([]byte, error) {
	var bound int64
	if op == C.STOW_JSON || op == C.STOW_BODY {
		var err error
		bound, err = s.invoke(C.STOW_PLAN, req, nil, nil)
		if err != nil {
			return nil, err
		}
	}
	out := replyBuffer(max(4096, bound))
	if out == nil {
		return nil, errReplyCapacity
	}
	n, err := s.invoke(op, req, body, out)
	if err != nil {
		return nil, err
	}
	next := C.enum_stow_op(C.STOW_TAKE)
	if n < 0 {
		if bound != 0 || n == math.MinInt64 {
			return nil, errors.New("blood: unexpected reply size; outcome uncertain")
		}
		next = op
		n = -n
	} else if n <= int64(len(out)) {
		return out[:n], nil
	} else {
		req, body = nil, nil
	}
	out = replyBuffer(n)
	if out == nil {
		return nil, fmt.Errorf("blood: cannot allocate %d-byte reply after dispatch; verify outcome", n)
	}
	got, err := s.invoke(next, req, body, out)
	if err != nil {
		return nil, err
	}
	if got != n {
		return nil, fmt.Errorf("blood: reply length changed from %d to %d", n, got)
	}
	return out, nil
}

func (s *Store) controlCall(req, body []byte) ([]byte, error) {
	if body != nil {
		return s.receive(C.STOW_BODY, req, body)
	}
	return s.receive(jsonOperation, req, nil)
}

func (s *Store) rawObjectCall(bucket, key string, span *storage.ObjectRange) ([]byte, error) {
	op := C.enum_stow_op(C.STOW_GET)
	req := struct {
		Op     string `json:"op"`
		Bucket string `json:"bucket"`
		Key    string `json:"key_b64"`
		Offset *int64 `json:"offset,omitempty"`
		Length *int64 `json:"length,omitempty"`
	}{Op: "get_object", Bucket: bucket, Key: b64Key(key)}
	if span != nil {
		op = C.STOW_RANGE
		req.Op, req.Offset, req.Length = "get_object_range", &span.Offset, &span.Length
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("blood: encode request: %w", err)
	}
	return s.receive(op, payload, nil)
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

var storageSentinels = map[string]error{
	"BucketNotFound":           storage.ErrBucketNotFound,
	"InvalidBucketName":        storage.ErrInvalidBucketName,
	"BucketExists":             storage.ErrBucketExists,
	"ObjectNotFound":           storage.ErrObjectNotFound,
	"InvalidKey":               storage.ErrInvalidKey,
	"InvalidUploadMarker":      storage.ErrInvalidUploadMarker,
	"InvalidUpload":            storage.ErrInvalidUpload,
	"InvalidPart":              storage.ErrInvalidPart,
	"ObjectUncertain":          storage.ErrObjectUncertain,
	"EntityTooSmall":           storage.ErrEntityTooSmall,
	"UploadNotFound":           storage.ErrUploadNotFound,
	"NoSuchUpload":             storage.ErrNoSuchUpload,
	"PreconditionFailed":       storage.ErrPreconditionFailed,
	"ChecksumMismatch":         storage.ErrChecksumMismatch,
	"MD5Mismatch":              storage.ErrMD5Mismatch,
	"BucketNotEmpty":           storage.ErrBucketNotEmpty,
	"MultipartUnsupported":     storage.ErrMultipartUnsupported,
	"WorkspaceFileUnsupported": storage.ErrWorkspaceFileUnsupported,
	"WorkspaceFileTooLarge":    storage.ErrWorkspaceFileTooLarge,
	"ChecksumTypeUnsupported":  storage.ErrChecksumTypeUnsupported,
	"SaveConflict":             storage.ErrSaveConflict,
	"InvalidSaveRequest":       storage.ErrInvalidSaveRequest,
	"SaveRequestConflict":      storage.ErrSaveRequestConflict,
	"SaveRequestNotFound":      storage.ErrSaveRequestNotFound,
	"SaveRequestNotCommitted":  storage.ErrSaveRequestNotCommitted,
	"SaveRequestUnknown":       storage.ErrSaveRequestUnknown,
	"SaveRequestFull":          storage.ErrSaveRequestFull,
	"SaveRequestsUnsupported":  storage.ErrSaveRequestsUnsupported,
}

func sentinelFor(code string) error { return storageSentinels[code] }
func decodeEnvelope(response []byte) (json.RawMessage, error) {
	var env envelope
	if err := json.Unmarshal(response, &env); err != nil {
		return nil, fmt.Errorf("blood: decode response: %w", err)
	}
	if !env.OK {
		if env.Error == "" {
			return nil, errors.New("blood: backend error")
		}
		if sentinel := sentinelFor(env.Error); sentinel != nil && env.Deleted == nil {
			return nil, sentinel
		}
		return nil, &bloodError{code: env.Error, message: env.Message, deleted: env.Deleted}
	}
	return env.Data, nil
}

func (s *Store) invokeLocked(req map[string]interface{}, body []byte) (json.RawMessage, error) {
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
	response, err := s.controlCall(payload, body)
	if err != nil {
		return nil, err
	}
	return decodeEnvelope(response)
}

func (s *Store) callLocked(req map[string]interface{}) (json.RawMessage, error) {
	return s.invokeLocked(req, nil)
}

func (s *Store) call(req map[string]interface{}) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callLocked(req)
}

func (s *Store) callBody(req map[string]interface{}, body []byte) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.invokeLocked(req, body)
}

type sizeHinter interface{ ReadSize() int64 }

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
