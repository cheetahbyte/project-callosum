//go:build darwin || linux

package localtools

import (
	"errors"
	"os"
	"syscall"
)

// lockDir takes a non-blocking exclusive flock on the open directory. The
// lock belongs to this open file, so a second open of the same directory, in
// any process, cannot take it until the first is closed or its process ends.
func lockDir(dir *os.File) error {
	conn, err := dir.SyscallConn()
	if err != nil {
		return err
	}
	var lockErr error
	if err := conn.Control(func(fd uintptr) {
		lockErr = syscall.Flock(int(fd), syscall.LOCK_EX|syscall.LOCK_NB)
	}); err != nil {
		return err
	}
	if errors.Is(lockErr, syscall.EWOULDBLOCK) {
		return errors.New("another Callosum writer is using this workspace; wait for it to finish")
	}
	if lockErr != nil {
		return errors.New("cannot lock the workspace for writing")
	}
	return nil
}
