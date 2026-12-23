package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/computer/control"
)

// privateState checks privacy before reading or creating any credentials.
// A trusted operator controls the state path and its parent directories.
func privateState(dir string, create bool) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if create {
		if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // G703: the operator names the state root, never a peer.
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
	info, err := os.Lstat(path) //nolint:gosec // G703: inspect the operator's state path without following the final symlink.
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

// The lock covers both socket replacement and modifications to pairing state.
// Never unlink the lock file: another owner could lock a different inode.
func lockState(dir string) (*os.File, error) {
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
		closeIgnoring(lock)
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("another owner is using this state directory")
		}
		return nil, err
	}
	return lock, nil
}

func closeIgnoring(c io.Closer) { _ = c.Close() }

func listenControl(ctx context.Context, dir string) (net.Listener, error) {
	sock := filepath.Join(dir, control.SocketName)
	if len(sock) > 103 {
		return nil, errors.New("control socket path is too long; use a shorter --state path")
	}
	info, err := os.Lstat(sock)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case info.Mode().Type() != fs.ModeSocket:
		return nil, errors.New("control socket path exists and is not a socket")
	default:
		if removeErr := os.Remove(sock); removeErr != nil {
			return nil, removeErr
		}
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "unix", sock)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		closeIgnoring(ln)
		return nil, err
	}
	return ln, nil
}
