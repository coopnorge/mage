//go:build unix

package k8sschemas

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// acquireCacheLock obtains an exclusive cross-process advisory file lock for
// cacheDir so concurrent mage invocations never clone or mutate the shared
// schema cache simultaneously. The lock file is intentionally left in place
// across unlocks to avoid POSIX flock unlink races.
func acquireCacheLock(cacheDir string) (func() error, error) {
	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
		return nil, fmt.Errorf("creating kubernetes-schemas cache parent directory: %w", err)
	}

	lockPath := cacheDir + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening cache lock file %s: %w", lockPath, err)
	}

	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err == nil {
			break
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		closeErr := f.Close()
		return nil, errors.Join(fmt.Errorf("acquiring cache lock %s: %w", lockPath, err), closeErr)
	}

	return func() error {
		unlockErr := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		closeErr := f.Close()
		return errors.Join(unlockErr, closeErr)
	}, nil
}
