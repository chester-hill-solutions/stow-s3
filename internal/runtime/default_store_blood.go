//go:build cgo && (darwin || linux)

package runtime

import (
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
)

// newDefaultMemoryStore uses the Blood backend for runtime.Open in Blood-linked
// builds. The store is still an in-memory store, so persistence and reset
// semantics are unchanged.
func newDefaultMemoryStore() (storage.Store, error) {
	return blood.NewMemoryStore()
}
