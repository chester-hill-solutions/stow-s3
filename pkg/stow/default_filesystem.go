//go:build !cgo || !(darwin || linux)

package stow

import (
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/fs"
)

// openDefaultFilesystemStore falls back to the Go filesystem store on targets
// where the native Blood library cannot be linked.
func openDefaultFilesystemStore(options FilesystemOptions) (storage.Store, error) {
	if options.Namespace != nil {
		return fs.NewFilesystemStoreWithNamespace(options.Dir, options.Namespace.inner)
	}
	return fs.NewFilesystemStore(options.Dir)
}
