package credstore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
)

const lockRetryDelay = 50 * time.Millisecond

// Lock waits until this process holds the current user's credential lock or
// ctx is done. The system releases the lock if the process dies.
//
// The lock file stays in dir after unlock. Deleting it would let one process
// lock the old file while another locks a new one.
func Lock(ctx context.Context, dir string) (unlock func() error, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("lock credentials: %w", err)
	}
	lock := flock.New(filepath.Join(dir, "credentials.lock"))
	if _, err := lock.TryLockContext(ctx, lockRetryDelay); err != nil {
		return nil, fmt.Errorf("lock credentials: %w", err)
	}
	return lock.Unlock, nil
}
