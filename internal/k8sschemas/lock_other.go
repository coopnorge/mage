//go:build !unix

package k8sschemas

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const cacheLockTimeout = 2 * time.Minute

func acquireCacheLock(cacheDir string) (func() error, error) {
	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
		return nil, fmt.Errorf("creating kubernetes-schemas cache parent directory: %w", err)
	}

	lockPath := cacheDir + ".lock"
	deadline := time.Now().Add(cacheLockTimeout)
	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if closeErr := f.Close(); closeErr != nil {
				removeErr := os.Remove(lockPath)
				return nil, errors.Join(closeErr, removeErr)
			}
			return func() error {
				if removeErr := os.Remove(lockPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
					return removeErr
				}
				return nil
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("creating cache lock file %s: %w", lockPath, err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for cache lock %s", lockPath)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
