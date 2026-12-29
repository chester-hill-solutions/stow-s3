//go:build cgo && (darwin || linux)

package blood

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func (s *Store) CreateMultipartUpload(_ context.Context, bucket, key string, opts storage.MultipartOptions) (*storage.MultipartUpload, error) {
	data, err := s.call(map[string]interface{}{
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
	data, err := s.call(map[string]interface{}{"op": "get_multipart", "upload_id": uploadID})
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
	data, err := s.callBody(map[string]interface{}{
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
	wireParts := make([]map[string]interface{}, 0, len(parts))
	for _, part := range parts {
		wireParts = append(wireParts, map[string]interface{}{
			"part_number": part.PartNumber,
			"etag":        part.ETag,
		})
	}
	data, err := s.call(map[string]interface{}{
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
	_, err := s.call(map[string]interface{}{"op": "abort_multipart", "upload_id": uploadID})
	return err
}

func (s *Store) ListParts(_ context.Context, uploadID string) ([]storage.PartInfo, error) {
	data, err := s.call(map[string]interface{}{"op": "list_parts", "upload_id": uploadID})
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

func (s *Store) ListPartsPage(_ context.Context, uploadID string, opts storage.ListPartsOptions) (*storage.ListPartsResult, error) {
	data, err := s.call(map[string]interface{}{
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
	_, err := s.call(map[string]interface{}{
		"op":        "validate_multipart",
		"upload_id": uploadID,
		"bucket":    bucket,
		"key_b64":   b64Key(key),
	})
	return err
}

func (s *Store) ListMultipartUploads(_ context.Context, bucket string, opts storage.MultipartListOptions) (*storage.MultipartListResult, error) {
	data, err := s.call(map[string]interface{}{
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
		CommonPrefixes     []string     `json:"common_prefixes"`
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
		CommonPrefixes:     resp.CommonPrefixes,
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
