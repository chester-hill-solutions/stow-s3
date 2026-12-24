//go:build cgo && (darwin || linux)

package blood

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func (s *Store) UsageRevision(_ context.Context) (uint64, error) {
	data, err := s.call(map[string]interface{}{"op": "usage_revision"})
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
	data, err := s.call(map[string]interface{}{"op": "scan_object_usage", "bucket": bucket})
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

func (s *Store) ResolveSaveRequest(_ context.Context, bucket, key, requestKey string) (storage.SaveReceipt, error) {
	response, err := s.call(map[string]interface{}{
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
