package fs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/chester-hill-solutions/stow-s3/internal/capacity"
)

const storeLockName = ".stow.lock"

type storeLock struct {
	file *os.File
	path string
}

func checkStoreLayout(dataDir string, namespace *capacity.Namespace) error {
	if _, err := os.Lstat(filepath.Join(dataDir, "state.json")); err == nil {
		return fmt.Errorf("cannot open a Blood store as a legacy filesystem store: check state.json and use a separate directory")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect filesystem store layout: %w", err)
	}
	if namespace == nil {
		if _, err := os.Lstat(filepath.Join(dataDir, ".capacity-binding.json")); !os.IsNotExist(err) {
			return capacity.ErrConflict
		}
	}
	return nil
}

func acquireStoreLock(dataDir string, namespace *capacity.Namespace) (*storeLock, error) {
	// Reject foreign layouts before creating a lock file and recheck after racing initializers.
	if err := checkStoreLayout(dataDir, namespace); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	lock, err := lockStoreFile(filepath.Join(dataDir, storeLockName))
	if err != nil {
		return nil, fmt.Errorf("acquire store lock: %w", err)
	}
	if err := checkStoreLayout(dataDir, namespace); err != nil {
		return nil, errors.Join(err, lock.release())
	}
	return lock, nil
}

func (l *storeLock) release() error {
	if l == nil {
		return nil
	}
	return l.file.Close()
}
