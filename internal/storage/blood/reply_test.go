//go:build cgo && (darwin || linux)

package blood

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

func TestReplyRevision(t *testing.T) {
	for _, kind := range []string{"memory", "filesystem"} {
		s, err := New(kind, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		ctx := t.Context()
		if err := s.CreateBucket(ctx, "reply"); err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{8, 4096, 8192} {
			for _, condition := range []string{"", "*"} {
				key := fmt.Sprintf("%d-%s", n, condition)
				before, err := s.UsageRevision(ctx)
				if err != nil {
					t.Fatal(err)
				}
				label := strings.Repeat("x", n)
				meta, err := s.PutObject(ctx, "reply", key, strings.NewReader("initial"), storage.PutOptions{IfNoneMatch: condition, Metadata: map[string]string{"label": label}})
				after, revErr := s.UsageRevision(ctx)
				if err != nil || revErr != nil || after != before+1 || meta.Metadata["label"] != label {
					t.Errorf("%s %s: revisions %d -> %d, put=%v revision=%v", kind, key, before, after, err, revErr)
				}
			}
		}
	}
}

const replyTarget = "../../../blood/target/"

func runReplyCommand(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %v: %v: %s", name, args, err, out)
	}
}

func runReplyFixture(t *testing.T, source, headers, archive string, flags ...string) {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "fixture")
	args := []string{"-I.", "-I" + headers}
	args = append(args, flags...)
	args = append(args, source, archive, "-o", binary)
	if runtime.GOOS == "linux" {
		args = append(args, "-lpthread", "-ldl", "-lm")
	}
	runReplyCommand(t, "cc", args...)
	runReplyCommand(t, binary, t.TempDir())
}

func TestReplyABI(t *testing.T) {
	var flags []string
	if os.Getenv("STOW_ABI_TRAP_FIXTURE") == "1" {
		checkTrappedStore(t)
		flags = append(flags, "-DSTOW_TRAP_FIXTURE")
	}
	runReplyFixture(t, "testdata/retaining.c", replyTarget, replyTarget+"libstow_blood.a", flags...)
}

// Only enable this against a private archive built after applying
// testdata/trap.patch. Never inject failures into a shared archive.
func checkTrappedStore(t *testing.T) {
	t.Helper()
	for _, capacity := range []int{512, 513} {
		dir := t.TempDir()
		s, err := NewFilesystemStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.invoke(jsonOperation, []byte(`{"op":"create_bucket","bucket":"reply"}`), nil, make([]byte, capacity))
		if err == nil || !strings.Contains(err.Error(), "arena_out_of_memory") || !s.closed {
			t.Fatalf("capacity %d: closed=%t, error=%v", capacity, s.closed, err)
		}
		if _, refused := err.(interface{ MutationNotDispatched() bool }); refused {
			t.Fatal("allocation trap misclassified as a proven refusal")
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := NewFilesystemStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		buckets, err := reopened.ListBuckets(t.Context())
		if closeErr := reopened.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if err != nil || len(buckets) != capacity-512 {
			t.Fatalf("capacity %d: buckets=%v, err=%v", capacity, buckets, err)
		}
	}
}

func TestReplyStaticCompatibility(t *testing.T) {
	const source = "testdata/compatibility.c"
	dir := t.TempDir()
	header, err := os.ReadFile("testdata/legacy.h")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stow_blood.h"), header, 0600); err != nil {
		t.Fatal(err)
	}
	runReplyFixture(t, source, dir, replyTarget+"libstow_blood.a")
	runReplyFixture(t, source, dir, replyTarget+"libstow_blood.a", "-O2", "-DCURRENT_CALLER", "-DOPEN_ONLY")
	if legacy := os.Getenv("STOW_BLOOD_LEGACY_ARCHIVE"); legacy != "" {
		runReplyFixture(t, source, dir, legacy, "-O2", "-DCURRENT_CALLER")
		runReplyFixture(t, source, replyTarget, legacy, "-O2", "-DCURRENT_CALLER")
	}
	for _, mode := range []string{"LEGACY_ONLY", "CLEANUP_TRAP"} {
		for _, opt := range []string{"-O0", "-O2"} {
			t.Run(mode+"/"+opt, func(t *testing.T) {
				base := filepath.Join(t.TempDir(), "legacy")
				runReplyCommand(t, "cc", opt, "-I"+dir, "-DLEGACY_LIBRARY", "-D"+mode, "-c", source, "-o", base+".o")
				runReplyCommand(t, "ar", "rcs", base+".a", base+".o")
				for _, headers := range []string{dir, replyTarget} {
					runReplyFixture(t, source, headers, base+".a", opt, "-DCURRENT_CALLER", "-D"+mode)
				}
			})
		}
	}
}

func TestReplyBuffer(t *testing.T) {
	for _, n := range []int64{-1, 0, math.MaxInt64} {
		if replyBuffer(n) != nil {
			t.Fatalf("accepted impossible reply length %d", n)
		}
	}
	if len(replyBuffer(4096)) != 4096 {
		t.Fatal("ordinary reply allocation refused")
	}
}

func TestLargeBinaryReply(t *testing.T) {
	ctx := t.Context()
	data := bytes.Repeat([]byte{0, 1, 255, 10}, 1<<17)
	for _, kind := range []string{"memory", "filesystem"} {
		s, err := New(kind, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err = s.CreateBucket(ctx, "reply"); err != nil {
			t.Fatal(err)
		}
		if _, err = s.PutObject(ctx, "reply", "key", bytes.NewReader(data), storage.PutOptions{}); err != nil {
			t.Fatal(err)
		}
		full, _, err := s.GetObject(ctx, "reply", "key")
		if err != nil {
			t.Fatal(err)
		}
		checkReplyBytes(t, full, data)
		part, _, err := s.OpenObjectRange(ctx, "reply", "key", storage.ObjectRange{Offset: 1, Length: int64(len(data) - 2)})
		if err != nil {
			t.Fatal(err)
		}
		checkReplyBytes(t, part, data[1:len(data)-1])
	}
}

// This also exercises direct delivery when the isolated ABI test build
// lowers its retention ceiling to 256 KiB. No mutations may repeat.
func TestLargeJSONReply(t *testing.T) {
	s, err := NewMemoryStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	if err := s.CreateBucket(ctx, "reply"); err != nil {
		t.Fatal(err)
	}
	label := strings.Repeat("a", 512<<10)
	opts := storage.PutOptions{IfNoneMatch: "*", Metadata: map[string]string{"label": label}}
	before, err := s.UsageRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutObject(ctx, "reply", "key", strings.NewReader("ok"), opts); err != nil {
		t.Fatal(err)
	}
	page, err := s.ListObjectsV2(ctx, "reply", storage.ListOptions{MaxKeys: 1})
	if err != nil || len(page.Objects) != 1 || page.Objects[0].Metadata["label"] != label {
		t.Fatalf("list metadata mismatch: %v", err)
	}
	after, err := s.UsageRevision(ctx)
	if err != nil || after != before+1 {
		t.Fatalf("revisions %d -> %d: %v", before, after, err)
	}
}

func checkReplyBytes(t *testing.T, r io.ReadCloser, want []byte) {
	t.Helper()
	defer r.Close()
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, want %d: %v", len(got), len(want), err)
	}
}

func TestReplyCancellationAndClose(t *testing.T) {
	s, err := NewMemoryStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	if err = s.CreateBucket(ctx, "reply"); err != nil {
		t.Fatal(err)
	}
	p, err := s.StageObject(ctx, "reply", "key", strings.NewReader("initial"), storage.PutOptions{Metadata: map[string]string{"label": strings.Repeat("z", 8192)}})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if r, _, err := s.GetObject(ctx, "reply", "key"); r != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled GET returned %v, %v", r, err)
	}
	if r, _, err := s.OpenObjectRange(ctx, "reply", "key", storage.ObjectRange{Length: 1}); r != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled range returned %v, %v", r, err)
	}
	if _, err = p.Commit(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err = s.HeadObject(t.Context(), "reply", "key"); !errors.Is(err, storage.ErrObjectNotFound) {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { _, err := p.Commit(t.Context()); done <- err }()
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil && err.Error() != "blood: store is closed" {
		t.Fatal(err)
	}
}

func TestReplyFilesystemRefusal(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires unprivileged permissions")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if s, err := NewFilesystemStore(dir); err == nil {
		_ = s.Close()
		t.Fatal("opened unwritable directory")
	}
}

func expandStoredReceipt(t *testing.T, dir, label string) {
	t.Helper()
	// Crafted legacy decode fixture: expand only the stored response. The
	// original request meaning and live object still carry the small label.
	// The reduced 256 KiB ABI must retry a body-bearing read, never the PUT.
	path := filepath.Join(dir, "state.json")
	state, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot struct{ Saves []json.RawMessage }
	if err := json.Unmarshal(state, &snapshot); err != nil || len(snapshot.Saves) != 1 {
		t.Fatalf("expected one seed receipt: %v", err)
	}
	seed := snapshot.Saves[0]
	marker := []byte("receipt-seed")
	if bytes.Count(seed, marker) != 1 || bytes.Count(state, seed) != 1 {
		t.Fatal("ambiguous seed receipt")
	}
	expanded := bytes.Replace(seed, marker, []byte(label), 1)
	if err := os.WriteFile(path, bytes.Replace(state, seed, expanded, 1), 0600); err != nil {
		t.Fatal(err)
	}
}

func seedReplayReceipt(t *testing.T, dir string, body []byte, opts storage.PutOptions) string {
	t.Helper()
	s, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	ctx := t.Context()
	if err := s.CreateBucket(ctx, "reply"); err != nil {
		t.Fatal(err)
	}
	meta, err := s.PutObject(ctx, "reply", "original", bytes.NewReader(body), opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return meta.VersionID
}

func checkLegacyReceipt(t *testing.T, receipt storage.SaveReceipt, version, label string) {
	t.Helper()
	if receipt.Meta == nil || receipt.Meta.VersionID != version || receipt.Meta.Metadata["label"] != label {
		t.Fatal("stored receipt did not preserve the original version and expanded metadata")
	}
}

func TestLargeReceiptReplay(t *testing.T) {
	dir := t.TempDir()
	ctx := t.Context()
	body := []byte{1, 0, 255, 4}
	opts := storage.PutOptions{
		RequestKey: "receipt", Guard: &storage.WriteGuard{Absent: true},
		Metadata: map[string]string{"label": "receipt-seed"},
	}
	version := seedReplayReceipt(t, dir, body, opts)
	label := strings.Repeat("r", 512<<10)
	expandStoredReceipt(t, dir, label)
	s, err := NewFilesystemStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before, err := s.UsageRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	receipt, found, err := s.ReplaySaveRequest(ctx, "reply", "original", body, opts)
	if err != nil || !found || !receipt.Replayed {
		t.Fatalf("receipt mismatch: found=%t replayed=%t err=%v", found, receipt.Replayed, err)
	}
	checkLegacyReceipt(t, receipt, version, label)
	if _, _, err := s.ReplaySaveRequest(ctx, "reply", "original", nil, opts); !errors.Is(err, storage.ErrSaveRequestConflict) {
		t.Fatalf("different body: %v", err)
	}
	resolved, err := s.ResolveSaveRequest(ctx, "reply", "original", opts.RequestKey)
	if err != nil {
		t.Fatalf("resolve legacy receipt: %v", err)
	}
	checkLegacyReceipt(t, resolved, version, label)
	opts.RequestKey = "new"
	if _, err := s.PutObject(ctx, "reply", "other", bytes.NewReader(body), opts); !errors.Is(err, storage.ErrSaveRequestFull) {
		t.Fatalf("new receipt alongside oversized history: %v", err)
	}
	if after, err := s.UsageRevision(ctx); err != nil || after != before {
		t.Fatalf("replay changed revision %d -> %d: %v", before, after, err)
	}
}

func TestReplyTrapStatus(t *testing.T) {
	for _, status := range []int64{-1, -8, -9} {
		s := new(Store)
		err := s.nativeError(jsonOperation, status, "trap diagnostic")
		if !strings.Contains(err.Error(), "trap diagnostic") || s.closed != (status != -1) {
			t.Fatalf("status %d: closed=%t, err=%v", status, s.closed, err)
		}
		if _, refused := err.(interface{ MutationNotDispatched() bool }); refused {
			t.Fatalf("trap %d classified as pre-dispatch refusal", status)
		}
	}
}

func TestReplyReservationRefusal(t *testing.T) {
	for range 16 {
		s, err := NewMemoryStore()
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		// Abandon a short reply until close.
		if n, err := s.invoke(jsonOperation, []byte(`{"op":"usage_revision"}`), nil, nil); err != nil || n <= 0 {
			t.Fatalf("hold reply: %d %v", n, err)
		}
	}
	s, err := NewMemoryStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.CreateBucket(t.Context(), "reply")
	refusal, ok := err.(interface{ MutationNotDispatched() bool })
	if !ok || !refusal.MutationNotDispatched() || !errors.Is(err, errReplyBusy) {
		t.Fatalf("expected explicit refusal: %v", err)
	}
}

func TestReplyObjectFraming(t *testing.T) {
	const header = `{"ok":true,"data":{"meta":{"size":%d},"body_len":%d}}`
	rangeAtEnd := &storage.ObjectRange{Offset: 2, Length: math.MaxInt64}
	for _, tc := range []struct {
		name  string
		frame string
		span  *storage.ObjectRange
		want  string
		valid bool
	}{
		{"binary", fmt.Sprintf(header, 3, 3) + "\na\n\x00", nil, "a\n\x00", true},
		{"empty", fmt.Sprintf(header, 0, 0) + "\n", nil, "", true},
		{"clipped", fmt.Sprintf(header, 4, 2) + "\nyz", rangeAtEnd, "yz", true},
		{"past-end", fmt.Sprintf(header, 1, 0) + "\n", rangeAtEnd, "", true},
		{"no-separator", fmt.Sprintf(header, 0, 0), nil, "", false},
		{"short", fmt.Sprintf(header, 3, 3) + "\na", nil, "", false},
		{"extra", fmt.Sprintf(header, 1, 1) + "\nab", nil, "", false},
		{"wrong-object-length", fmt.Sprintf(header, 3, 1) + "\na", nil, "", false},
		{"short-range", fmt.Sprintf(header, 4, 1) + "\ny", rangeAtEnd, "", false},
		{"no-length", `{"ok":true,"data":{"meta":{"size":0}}}` + "\n", nil, "", false},
		{"no-meta", `{"ok":true,"data":{"body_len":0}}` + "\n", nil, "", false},
		{"no-size", `{"ok":true,"data":{"meta":{},"body_len":0}}` + "\n", nil, "", false},
		{"null-size", `{"ok":true,"data":{"meta":{"size":null},"body_len":0}}` + "\n", nil, "", false},
		{"null-length", `{"ok":true,"data":{"meta":{"size":0},"body_len":null}}` + "\n", nil, "", false},
		{"negative-size", fmt.Sprintf(header, -1, 0) + "\n", rangeAtEnd, "", false},
		{"negative", fmt.Sprintf(header, 1, -1) + "\n", nil, "", false},
		{"overflow", fmt.Sprintf(header, 1, math.MaxInt64) + "\n", nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta, data, err := decodeObjectReply([]byte(tc.frame), tc.span)
			if tc.valid {
				if err != nil || meta == nil || string(data) != tc.want {
					t.Fatalf("reply = %v, %q, %v", meta, data, err)
				}
			} else if err == nil || meta != nil || data != nil {
				t.Fatalf("accepted invalid frame: %v, %q, %v", meta, data, err)
			}
		})
	}
	_, _, err := decodeObjectReply([]byte(`{"ok":false,"error":"ObjectNotFound"}`), nil)
	if !errors.Is(err, storage.ErrObjectNotFound) {
		t.Fatalf("unframed error: %v", err)
	}
}
