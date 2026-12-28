package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/fs"
)

type missingReply struct {
	storage.Store
	puts    int
	scanErr error
}

func (s *missingReply) ListBuckets(ctx context.Context) ([]storage.BucketInfo, error) {
	if s.scanErr != nil {
		return nil, s.scanErr
	}
	return s.Store.ListBuckets(ctx)
}

func (s *missingReply) PutObject(ctx context.Context, b, k string, r io.Reader, o storage.PutOptions) (*storage.ObjectMeta, error) {
	s.puts++
	_, err := s.Store.PutObject(ctx, b, k, r, o)
	if err != nil {
		return nil, err
	}
	return nil, io.ErrUnexpectedEOF
}

func TestOnlyProvenAbsentDeleteSkipsReconciliation(t *testing.T) {
	var state usageState
	state.finishDelete("key", 0, false, storage.ErrObjectNotFound)
	if state.usageDirty || state.usageRevision != 0 {
		t.Fatal("absent delete invalidated usage")
	}
	state.finishDelete("key", 0, false, errors.Join(storage.ErrObjectNotFound, io.ErrUnexpectedEOF))
	if !state.usageDirty {
		t.Fatal("unknown outcome treated as absent")
	}
}

func TestLostReplyReconciliationRetry(t *testing.T) {
	for _, backend := range []Backend{BackendMemory, BackendFilesystem} {
		for _, condition := range []string{"", "*"} {
			for _, opts := range []Options{{MaxBytes: 7}, {MaxObjects: 1}} {
				opts.Backend = backend
				t.Run(fmt.Sprintf("%s/condition=%q/objects=%d", backend, condition, opts.MaxObjects), func(t *testing.T) {
					checkLostReplyRetry(t, condition, opts)
				})
			}
		}
	}
}

func TestMissingReservationResolution(t *testing.T) {
	f := newValidationRecoveryFixture(t, false, false)
	ctx := t.Context()
	f.store.lookupErr = errors.Join(storage.ErrUploadNotFound, io.ErrUnexpectedEOF)
	if err := f.instance.RefreshUsage(ctx); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("lost lookup error: %v", err)
	}
	if _, err := f.instance.PutObject(ctx, "probe", "other", []byte("12345678"), PutOptions{}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("uncertain reservation: %v", err)
	}
	assertNativeAbortState(t, f.instance, false, true)
	f.store.lookupErr = nil
	if err := f.instance.RefreshUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.instance.PutObject(ctx, "probe", "other", []byte("12345678"), PutOptions{}); err != nil {
		t.Fatalf("confirmed absence stranded quota: %v", err)
	}
	if len(f.instance.multipart) != 0 || f.instance.reservedBytes != 0 || f.instance.reservedObjects != 0 {
		t.Fatal("confirmed absence retained reservations")
	}
}

type dispatchRefusal struct{ error }

func (dispatchRefusal) MutationNotDispatched() bool { return true }

func TestUsageDispatchRefusal(t *testing.T) {
	refused := dispatchRefusal{io.ErrShortBuffer}
	var state usageState
	if state.recordMutation(refused) || state.usageDirty || state.usageRevision != 0 {
		t.Fatal("pre-dispatch refusal invalidated usage")
	}
	if state.recordMutation(errors.Join(refused, io.ErrUnexpectedEOF)) || !state.usageDirty {
		t.Fatal("mixed outcome skipped reconciliation")
	}
	if !state.recordMutation(storage.CommittedError(refused)) {
		t.Fatal("lost committed mutation")
	}
}

func checkLostReplyRetry(t *testing.T, condition string, opts Options) {
	t.Helper()

	backing := &missingReply{}
	if opts.Backend == BackendFilesystem {
		var err error
		backing.Store, err = fs.NewFilesystemStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
	} else {
		backing.Store = storage.NewMemoryStore()
	}
	s, err := OpenWithStore(opts, backing, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	mustCreateBucket(t, ctx, s, "reply")
	if _, err = s.PutObject(ctx, "reply", "key", []byte("initial"), PutOptions{IfNoneMatch: condition}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	backing.scanErr = io.ErrClosedPipe
	if _, err = s.PutObject(ctx, "reply", "other", []byte("x"), PutOptions{}); !errors.Is(err, backing.scanErr) || !s.usageDirty {
		t.Fatalf("failed scan: %v dirty=%t", err, s.usageDirty)
	}
	backing.scanErr = nil
	if _, err = s.PutObject(ctx, "reply", "other", []byte("x"), PutOptions{}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("retry: %v", err)
	}
	if s.Usage() != (Usage{Objects: 1, Bytes: 7}) || backing.puts != 1 {
		t.Fatalf("usage=%+v puts=%d", s.Usage(), backing.puts)
	}
}
