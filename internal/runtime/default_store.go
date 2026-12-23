//go:build !cgo || !(darwin || linux)

package runtime

import "github.com/chester-hill-solutions/stow-s3/internal/storage"

// newDefaultMemoryStore is the legacy Go in-memory store when the Blood
// backend is not linked.
func newDefaultMemoryStore() (storage.Store, error) {
	return storage.NewMemoryStore(), nil
}
