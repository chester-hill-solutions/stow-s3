//go:build cgo && (darwin || linux)

package stow

import (
	"github.com/chester-hill-solutions/stow-s3/internal/storage"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/blood"
	"github.com/chester-hill-solutions/stow-s3/internal/storage/fs"
)

// openDefaultFilesystemStore uses the Blood filesystem store for ordinary
// filesystem runtimes. Capacity-namespace binding is still only implemented by
// the legacy Go filesystem store, so a Namespace keeps that path.
func openDefaultFilesystemStore(options FilesystemOptions) (storage.Store, error) {
	if options.Namespace != nil {
		return fs.NewFilesystemStoreWithNamespace(options.Dir, options.Namespace.inner)
	}
	return blood.NewFilesystemStore(options.Dir)
}
