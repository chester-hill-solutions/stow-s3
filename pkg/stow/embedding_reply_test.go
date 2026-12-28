//go:build linux || darwin

package stow_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

func TestEmbeddingSixteenMiBMetadata(t *testing.T) {
	s, err := stow.Open(stow.Options{MaxBytes: 2, MaxObjects: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if err := s.CreateBucket(ctx, "reply"); err != nil {
		t.Fatal(err)
	}
	label := strings.Repeat("x", 16<<20)
	first, err := s.PutObject(ctx, "reply", "key", []byte("ok"), stow.PutOptions{
		IfNoneMatch: "*", Metadata: map[string]string{"label": label},
	})
	if err != nil || first.Metadata["label"] != label {
		t.Fatalf("conditional PUT: %v, usage=%+v", err, s.Usage())
	}
	if u := s.Usage(); u.Objects != 1 || u.Bytes != 2 {
		t.Fatalf("usage: %+v", u)
	}
	head, err := s.HeadObject(ctx, "reply", "key")
	if err != nil || head.Metadata["label"] != label || head.ETag != first.ETag {
		t.Fatalf("HEAD: %v", err)
	}
}

func TestEmbeddingReplyQuota(t *testing.T) {
	for _, disk := range []bool{false, true} {
		for _, n := range []int{8, 4096, 8192} {
			for _, condition := range []string{"", "*"} {
				for _, opts := range []stow.Options{{MaxObjects: 1}, {MaxBytes: 7}} {
					t.Run(fmt.Sprintf("disk=%t/meta=%d/objects=%d/condition=%q", disk, n, opts.MaxObjects, condition), func(t *testing.T) {
						checkEmbeddingReplyQuota(t, disk, n, condition, opts)
					})
				}
			}
		}
	}
}

func checkEmbeddingReplyQuota(t *testing.T, disk bool, n int, condition string, opts stow.Options) {
	t.Helper()

	var s *stow.Runtime
	var err error
	if disk {
		s, err = stow.OpenFilesystem(stow.FilesystemOptions{Options: opts, Dir: t.TempDir()})
	} else {
		s, err = stow.Open(opts)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if err := s.CreateBucket(ctx, "reply"); err != nil {
		t.Fatal(err)
	}
	label := strings.Repeat("x", n)
	first, err := s.PutObject(ctx, "reply", "key", []byte("initial"), stow.PutOptions{IfNoneMatch: condition, Metadata: map[string]string{"label": label}})
	if err != nil || first.Metadata["label"] != label || first.ETag == "" {
		t.Fatalf("initial PUT: %v", err)
	}
	assertReplyQuota(t, s)
	if _, err = s.PutObject(ctx, "reply", "key", []byte("changed"), stow.PutOptions{IfNoneMatch: "*"}); !errors.Is(err, stow.ErrPreconditionFailed) {
		t.Fatalf("conditional retry: %v", err)
	}
	got, err := s.GetObject(ctx, "reply", "key")
	if err != nil || string(got.Data) != "initial" || got.Metadata["label"] != label || got.ETag != first.ETag {
		t.Errorf("readback mismatch: %v", err)
	}
	assertReplyQuota(t, s)
}

func assertReplyQuota(t *testing.T, s *stow.Runtime) {
	t.Helper()
	if u := s.Usage(); u.Objects != 1 || u.Bytes != 7 {
		t.Errorf("usage: %+v", u)
	}
	if _, err := s.PutObject(t.Context(), "reply", "other", []byte("x"), stow.PutOptions{}); !errors.Is(err, stow.ErrQuotaExceeded) {
		t.Errorf("second put: %v", err)
	}
}

func TestEmbeddingReceiptLimit(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := filesystemRuntime(t, dir, stow.Options{})
	if err := s.CreateBucket(ctx, "reply"); err != nil {
		t.Fatal(err)
	}
	_, condition, err := s.ReadForSave(ctx, "reply", "key")
	if err != nil {
		t.Fatal(err)
	}
	label := strings.Repeat("x", 8192)
	opts := stow.SaveOptions{Condition: condition, RequestKey: "accepted", PutOptions: stow.PutOptions{Metadata: map[string]string{"label": label}}}
	for _, replay := range []bool{false, true} {
		result, err := s.SaveObject(ctx, "reply", "key", []byte("initial"), opts)
		if err != nil || result.Outcome != stow.SaveCommitted || result.Replayed != replay || result.Object.Metadata["label"] != label {
			t.Fatalf("conditional save: replay=%t outcome=%s err=%v", result.Replayed, result.Outcome, err)
		}
	}
	before := s.Usage()
	if before.Bytes != 7 || before.Objects != 1 {
		t.Fatalf("accepted usage: %+v", before)
	}
	opts.RequestKey = "oversize"
	opts.Condition = stow.ReplacementCondition()
	opts.PutOptions.Metadata["label"] = strings.Repeat("x", 65537)
	result, err := s.SaveObject(ctx, "reply", "key", []byte("changed length"), opts)
	if !errors.Is(err, stow.ErrSaveRequestFull) || result.Outcome != stow.SaveNotCommitted || result.Replayed {
		t.Fatalf("oversized save: outcome=%s replay=%t err=%v", result.Outcome, result.Replayed, err)
	}
	checkRefusedReceipt(t, s, before, label)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	checkRefusedReceipt(t, filesystemRuntime(t, dir, stow.Options{}), before, label)
}

func checkRefusedReceipt(t *testing.T, s *stow.Runtime, before stow.Usage, label string) {
	t.Helper()
	got, err := s.GetObject(t.Context(), "reply", "key")
	if err != nil || string(got.Data) != "initial" || got.Metadata["label"] != label || s.Usage() != before {
		t.Fatalf("changed object or usage: %+v err=%v", s.Usage(), err)
	}
	missing, err := s.ResolveSave(t.Context(), "reply", "key", "oversize")
	if !errors.Is(err, stow.ErrSaveRequestNotFound) || missing.Outcome != stow.SaveUnknown {
		t.Fatalf("unexpected receipt: %s err=%v", missing.Outcome, err)
	}
}
