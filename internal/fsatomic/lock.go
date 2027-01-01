package fsatomic

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// lockPoll is how often somebody who waits for a lock looks again.
const lockPoll = 200 * time.Millisecond

// LockDir takes the lock of the folder dir, and waits for it until ctx ends. It is a flock on
// the folder itself: it holds between programs, leaves no file behind, and ends with the
// program that holds it, however that ends.
func LockDir(ctx context.Context, dir string) (unlock func(), err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("failed to open directory for lock: %w", err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // closing gives the lock back
		}
		if errors.Is(err, syscall.EWOULDBLOCK) {
			select {
			case <-time.After(lockPoll):
				continue
			case <-ctx.Done():
				err = ctx.Err()
			}
		}
		_ = f.Close() // nothing was written
		return nil, err
	}
}
