//go:build cgo && (darwin || linux)

package runtime

import (
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
)

func newDefaultMemoryStore() (storage.Store, error) {
	return blood.NewMemoryStore()
}
