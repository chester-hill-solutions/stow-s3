//go:build cgo && (darwin || linux)

package blood

/*
#cgo CFLAGS: -I${SRCDIR}/../../../blood/target
#cgo darwin LDFLAGS: ${SRCDIR}/../../../blood/target/libstow_blood.a
#cgo linux LDFLAGS: ${SRCDIR}/../../../blood/target/libstow_blood.a -lpthread -ldl -lm
#include <stdint.h>
#include <stddef.h>
#include <stdio.h>
#include "stow_blood.h"

typedef struct {
	uint64_t handle;
	char detail[512];
} stow_open_result;

static stow_open_result stow_go_open(const uint8_t *kind, size_t kind_len, const uint8_t *dir, size_t dir_len) {
	stow_open_result result = {0};
	blood_thread_enter();
	result.handle = stow_blood_open_with_error(kind, kind_len, dir, dir_len, (uint8_t *)result.detail, sizeof result.detail);
	if (!result.handle && !result.detail[0]) {
		int code = blood_cdylib_last_trap();
		if (code) {
			snprintf(result.detail, sizeof result.detail, "trap %d: %s", code, blood_last_trap_msg());
		}
	}
	return result;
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
	"encoding/base64"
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
	result := C.stow_go_open(kindPtr, C.size_t(len(kindBytes)), dirPtr, C.size_t(len(dirBytes)))
	if result.handle == 0 {
		return nil, fmt.Errorf("blood: open %s store failed: %s", kind, C.GoString(&result.detail[0]))
	}
	return &Store{handle: uint64(result.handle), durableSaves: kind == "filesystem"}, nil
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

var storageSentinels = map[string]error{
	"BucketNotFound":           storage.ErrBucketNotFound,
	"InvalidBucketName":        storage.ErrInvalidBucketName,
	"BucketExists":             storage.ErrBucketExists,
	"ObjectNotFound":           storage.ErrObjectNotFound,
	"InvalidKey":               storage.ErrInvalidKey,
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

func rawObjectCall(handle uint64, payload []byte, ranged bool) ([]byte, error) {
	var reqPtr *C.uint8_t
	if len(payload) > 0 {
		reqPtr = (*C.uint8_t)(unsafe.Pointer(&payload[0]))
	}
	out := make([]byte, 4096)
	for {
		var n int64
		if ranged {
			n = int64(C.stow_go_get_object_range(C.uint64_t(handle), reqPtr, C.size_t(len(payload)), (*C.uint8_t)(unsafe.Pointer(&out[0])), C.size_t(len(out))))
		} else {
			n = int64(C.stow_go_get_object(C.uint64_t(handle), reqPtr, C.size_t(len(payload)), (*C.uint8_t)(unsafe.Pointer(&out[0])), C.size_t(len(out))))
		}
		if n < 0 {
			return nil, fmt.Errorf("blood: get failed (%d): %s", n, lastTrap())
		}
		if n > int64(len(out)) {
			out = make([]byte, n)
			continue
		}
		if trap := int32(C.blood_cdylib_last_trap()); trap != 0 {
			return nil, fmt.Errorf("blood: get trapped: %s", lastTrap())
		}
		return out[:n], nil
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
