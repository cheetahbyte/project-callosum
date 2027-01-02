//go:build darwin || linux

package localtools

import (
	"errors"
	"os"
	"syscall"
)

const writerSupported = true

func lockDir(dir *os.File, exclusive bool) error {
	how := syscall.LOCK_SH
	if exclusive {
		how = syscall.LOCK_EX
	}
	conn, err := dir.SyscallConn()
	if err != nil {
		return err
	}
	var lockErr error
	if err := conn.Control(func(fd uintptr) {
		lockErr = syscall.Flock(int(fd), how|syscall.LOCK_NB)
	}); err != nil {
		return err
	}
	if errors.Is(lockErr, syscall.EWOULDBLOCK) {
		return ErrBusy
	}
	if lockErr != nil {
		return errors.New("cannot lock the workspace for writing")
	}
	return nil
}

// releaseDir unlocks and closes the directory. Closing alone is not enough:
// a child process forked meanwhile shares the open file until it execs, and
// would keep the writer slot taken.
func releaseDir(dir *os.File) error {
	conn, err := dir.SyscallConn()
	if err != nil {
		return errors.Join(err, dir.Close())
	}
	var unlockErr error
	err = conn.Control(func(fd uintptr) {
		unlockErr = syscall.Flock(int(fd), syscall.LOCK_UN)
	})
	return errors.Join(err, unlockErr, dir.Close())
}
