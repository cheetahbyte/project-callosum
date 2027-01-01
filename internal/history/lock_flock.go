//go:build darwin || linux

package history

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

func flock(f *os.File, how int) error {
	conn, err := f.SyscallConn()
	if err != nil {
		return err
	}
	var lockErr error
	if err := conn.Control(func(fd uintptr) {
		for {
			lockErr = syscall.Flock(int(fd), how|syscall.LOCK_NB)
			if !errors.Is(lockErr, syscall.EINTR) {
				return
			}
		}
	}); err != nil {
		return err
	}
	return lockErr
}

func openLockFile(root *os.Root, name string) (*os.File, error) {
	f, err := openCreate(root, name)
	if err != nil {
		return nil, fsError("cannot open a lock file", err)
	}
	return f, nil
}

func lockTry(root *os.Root, name string) (*os.File, error) {
	return lockTryAs(root, name, syscall.LOCK_EX)
}

// lockProbe is lockTry for a lock that excludes only exclusive ones, so that
// concurrent probes do not take each other for an owner.
func lockProbe(root *os.Root, name string) (*os.File, error) {
	return lockTryAs(root, name, syscall.LOCK_SH)
}

func lockTryAs(root *os.Root, name string, how int) (*os.File, error) {
	f, err := openLockFile(root, name)
	if err != nil {
		return nil, err
	}
	if err := flock(f, how); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("history: %w", ErrConflict)
		}
		return nil, fmt.Errorf("history: cannot lock the conversation: %w", ErrStorage)
	}
	return f, nil
}

var lockBusy func(name string)

func lockWait(ctx context.Context, root *os.Root, name string, wait time.Duration, busy error) (*os.File, error) {
	return lockWaitAs(ctx, root, name, syscall.LOCK_EX, wait, busy)
}

func lockShared(ctx context.Context, root *os.Root, name string, wait time.Duration, busy error) (*os.File, error) {
	return lockWaitAs(ctx, root, name, syscall.LOCK_SH, wait, busy)
}

func unlock(f *os.File) error { return flock(f, syscall.LOCK_UN) }

func lockWaitAs(ctx context.Context, root *os.Root, name string, how int, wait time.Duration, busy error) (*os.File, error) {
	f, err := openLockFile(root, name)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err := flock(f, how)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("history: cannot lock %s: %w", name, ErrStorage)
		}
		if lockBusy != nil {
			lockBusy(name)
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return nil, fmt.Errorf("history: %w", busy)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("history: %w", ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}
