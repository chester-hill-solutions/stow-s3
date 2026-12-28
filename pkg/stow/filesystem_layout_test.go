//go:build darwin || linux

package stow_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
	"github.com/chester-hill-solutions/stow-s3/pkg/stow"
)

// A competing opener may hold the shared layout lock before it has published
// state.json. Even a refused legacy open must leave that directory alone.
func TestFilesystemBusyBeforeLayoutPublication(t *testing.T) {
	dir := t.TempDir()
	lock, err := os.Create(filepath.Join(dir, ".stow.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	for _, namespace := range []*stow.CapacityNamespace{nil, recoveryNamespace(t)} {
		if store, err := stow.OpenFilesystem(stow.FilesystemOptions{Dir: dir, Namespace: namespace}); err == nil {
			store.Close()
			t.Fatal("second opener acquired a busy store")
		} else if (namespace != nil || !blood.Available()) && !errors.Is(err, syscall.EWOULDBLOCK) {
			t.Fatalf("expected Go filesystem lock contention, got %v", err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 1 || entries[0].Name() != ".stow.lock" {
			t.Fatalf("busy open changed layout: %v, %v", entries, err)
		}
	}
}

func TestFilesystemBackendLayoutOnReopen(t *testing.T) {
	for _, namespace := range []*stow.CapacityNamespace{nil, recoveryNamespace(t)} {
		opts := stow.FilesystemOptions{Dir: t.TempDir(), Namespace: namespace}
		wantBlood := blood.Available() && namespace == nil
		for i := 0; i < 2; i++ {
			store := recoveryStore(t, opts)
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			buckets, err := os.Lstat(filepath.Join(opts.Dir, "buckets"))
			if err != nil || buckets.IsDir() == wantBlood {
				t.Fatalf("want Blood=%t; buckets=%v err=%v", wantBlood, buckets, err)
			}
			for name, present := range map[string]bool{"state.json": wantBlood, ".multipart": !wantBlood} {
				_, err := os.Lstat(filepath.Join(opts.Dir, name))
				if (present && err != nil) || (!present && !os.IsNotExist(err)) {
					t.Fatalf("want %s present=%t, error=%v", name, present, err)
				}
			}
		}
	}
}
