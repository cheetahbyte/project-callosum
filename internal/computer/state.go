//go:build darwin || linux

package computer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// PrivateState checks privacy before reading or creating any credentials.
// A trusted operator controls the state path and its parent directories.
func PrivateState(dir string, create bool) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	if err := checkPrivate(dir, true); err != nil {
		return "", err
	}
	for _, name := range []string{"identity.key", "identity.crt", "computers.json", "runtime.json"} {
		if err := checkPrivate(filepath.Join(dir, name), false); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return dir, nil
}

func checkPrivate(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(owner.Uid) != os.Geteuid() || info.Mode().Perm()&0o077 != 0 ||
		(directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return fmt.Errorf("%s must be owner-only and not a symlink (directory 0700, files 0600)", path)
	}
	return nil
}

// LockState takes the owner lock of a private state directory, or fails at
// once. The lock covers both socket replacement and modifications to pairing state.
// Never unlink the lock file: another owner could lock a different inode.
func LockState(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "owner.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // operator-owned private state directory
	if err != nil {
		return nil, err
	}
	raw, err := lock.SyscallConn()
	if err == nil {
		var flockErr error
		err = raw.Control(func(fd uintptr) { flockErr = syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB) })
		if err == nil {
			err = flockErr
		}
	}
	if err != nil {
		agentClose(lock)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another owner is using this state directory")
		}
		return nil, err
	}
	return lock, nil
}

// Contains reports whether path, whose links are resolved, is root or below
// it. It compares directories by identity, not spelling, such as case aliases
// on macOS.
func Contains(root, path string) (bool, error) {
	ancestor, err := os.Stat(root)
	if err != nil {
		return false, err
	}
	for ; ; path = filepath.Dir(path) {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		if os.SameFile(ancestor, info) {
			return true, nil
		}
		if filepath.Dir(path) == path {
			return false, nil
		}
	}
}
