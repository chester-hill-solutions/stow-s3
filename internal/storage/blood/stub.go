//go:build !cgo || !(darwin || linux)

// Package blood is the cgo bridge to the Blood storage backend. Without the
// `blood` build tag the bridge is not linked, so constructors report why.
package blood

import (
	"errors"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

// ErrUnavailable explains why the Blood backend cannot be opened in this build.
var ErrUnavailable = errors.New("blood backend requires building with -tags blood and blood/target/libstow_blood.a")

// Available reports whether this build links the Blood backend.
func Available() bool { return false }

// IsStore reports whether store is a Blood-backed store.
func IsStore(any) bool { return false }

// Store is the placeholder type for the unlinked build.
type Store struct{}

// NewMemoryStore is unavailable without the `blood` build tag.
func NewMemoryStore() (storage.Store, error) { return nil, ErrUnavailable }

// NewFilesystemStore is unavailable without the `blood` build tag.
func NewFilesystemStore(string) (storage.Store, error) { return nil, ErrUnavailable }

// New is unavailable without the `blood` build tag.
func New(string, string) (storage.Store, error) { return nil, ErrUnavailable }
