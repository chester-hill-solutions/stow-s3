//go:build !cgo || !(darwin || linux)

package runtime

import "github.com/chester-hill-solutions/stow-s3/internal/storage"

func newDefaultMemoryStore() (storage.Store, error) {
	return storage.NewMemoryStore(), nil
}
