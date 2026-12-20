//go:build darwin || linux

package hosted

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"
)

// bindSocket secures the socket's directory, takes the exclusive lock on
// path+".lock", replaces a stale socket and binds path with mode 0600. The
// lock is held until the returned file is closed.
func bindSocket(path string) (net.Listener, *os.File, error) {
	if err := secureDir(filepath.Dir(path)); err != nil {
		return nil, nil, err
	}
	lock, err := lockSocket(path + ".lock")
	if err != nil {
		return nil, nil, err
	}
	ln, err := bindLocked(path)
	if err != nil {
		_ = lock.Close() // the bind error is the one to report
		return nil, nil, err
	}
	return ln, lock, nil
}

// secureDir checks that dir is a real directory owned by the effective user
// and closed to group and others, creating it when it is missing. It never
// changes an existing directory.
func secureDir(dir string) error {
	fi, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if mkErr := os.Mkdir(dir, 0o700); mkErr != nil {
			return fmt.Errorf("hosted: cannot create the socket directory %s: %w", dir, mkErr)
		}
		fi, err = os.Lstat(dir)
	}
	if err != nil {
		return fmt.Errorf("hosted: cannot inspect the socket directory %s: %w", dir, err)
	}
	if !fi.IsDir() {
		return fmt.Errorf("hosted: the socket directory %s is not a directory (symbolic links are refused); choose another path", dir)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("hosted: cannot read the owner of the socket directory %s", dir)
	}
	if int64(st.Uid) != int64(os.Geteuid()) {
		return fmt.Errorf("hosted: the socket directory %s is owned by another user; choose a directory you own", dir)
	}
	if perm := fi.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("hosted: the socket directory %s is accessible to other users (mode %#o); run chmod 700 on it or choose another directory", dir, perm)
	}
	return nil
}

// lockSocket takes an exclusive, non-blocking flock on name. The lock file
// is never removed: removing it would let two hosts lock different files.
func lockSocket(name string) (*os.File, error) {
	f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // the path is the caller's socket path in a directory checked by secureDir
	if err != nil {
		return nil, fmt.Errorf("hosted: cannot open the socket lock file: %w", err)
	}
	conn, err := f.SyscallConn()
	if err != nil {
		_ = f.Close() // the lock error is the one to report
		return nil, fmt.Errorf("hosted: cannot lock the socket: %w", err)
	}
	var lockErr error
	if err := conn.Control(func(fd uintptr) {
		for {
			lockErr = syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB)
			if !errors.Is(lockErr, syscall.EINTR) {
				return
			}
		}
	}); err != nil {
		lockErr = err
	}
	if lockErr != nil {
		_ = f.Close() // the lock error is the one to report
		if errors.Is(lockErr, syscall.EWOULDBLOCK) {
			return nil, errors.New("hosted: another host is already serving this socket")
		}
		return nil, fmt.Errorf("hosted: cannot lock the socket: %w", lockErr)
	}
	return f, nil
}

// bindLocked removes a stale socket at path and binds a new one with mode
// 0600. The caller holds the socket's lock, so no live host owns path.
func bindLocked(path string) (net.Listener, error) {
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("hosted: cannot inspect the socket path: %w", err)
	case fi.Mode().Type() != fs.ModeSocket:
		return nil, fmt.Errorf("hosted: %s exists and is not a socket; remove it or choose another path", path)
	default:
		if rmErr := os.Remove(path); rmErr != nil {
			return nil, fmt.Errorf("hosted: cannot remove the stale socket: %w", rmErr)
		}
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "unix", path)
	if err != nil {
		return nil, fmt.Errorf("hosted: cannot bind the socket: %w", err)
	}
	if err := secureSocket(path); err != nil {
		_ = ln.Close() // removes the socket; the permission error is the one to report
		return nil, err
	}
	return ln, nil
}

// secureSocket sets the socket's mode to 0600 and verifies it.
func secureSocket(path string) error {
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("hosted: cannot restrict the socket's permissions: %w", err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("hosted: cannot inspect the socket: %w", err)
	}
	if fi.Mode().Type() != fs.ModeSocket || fi.Mode().Perm() != 0o600 {
		return errors.New("hosted: the socket's permissions could not be restricted to 0600")
	}
	return nil
}
