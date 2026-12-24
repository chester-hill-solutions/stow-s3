//go:build cgo && (darwin || linux)

package storage_test

import (
	"testing"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
)

// extraBackendFactories runs the whole storage contract against the Blood
// implementation when the blood build tag is enabled.
func extraBackendFactories(t *testing.T) []storeFactory {
	t.Helper()
	return []storeFactory{
		{
			name: "blood-memory",
			new: func(t *testing.T) storage.Store {
				t.Helper()
				store, err := blood.NewMemoryStore()
				if err != nil {
					t.Fatalf("new blood memory store: %v", err)
				}
				return store
			},
		},
		{
			name: "blood-filesystem",
			new: func(t *testing.T) storage.Store {
				t.Helper()
				store, err := blood.NewFilesystemStore(t.TempDir())
				if err != nil {
					t.Fatalf("new blood filesystem store: %v", err)
				}
				return store
			},
		},
	}
}
