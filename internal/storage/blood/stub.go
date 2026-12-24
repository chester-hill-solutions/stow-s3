//go:build !cgo || !(darwin || linux)

package blood

import (
	"errors"

	"github.com/chester-hill-solutions/stow-s3/internal/storage"
)

var ErrUnavailable = errors.New("blood backend requires building with -tags blood and blood/target/libstow_blood.a")

func Available() bool { return false }

func IsStore(interface{}) bool { return false }

type Store struct{}

func NewMemoryStore() (storage.Store, error) { return nil, ErrUnavailable }

func NewFilesystemStore(string) (storage.Store, error) { return nil, ErrUnavailable }

func New(string, string) (storage.Store, error) { return nil, ErrUnavailable }
