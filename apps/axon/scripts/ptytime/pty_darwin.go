package main

import (
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPty does what posix_openpt, grantpt, unlockpt, and ptsname do in libc.
func openPty() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := master.Fd()
	var name [128]byte
	for _, req := range []struct {
		op  uintptr
		arg uintptr
	}{
		{unix.TIOCPTYGRANT, 0},
		{unix.TIOCPTYUNLK, 0},
		{unix.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))}, // #nosec G103 -- TIOCPTYGNAME takes a pointer to the caller's buffer
	} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req.op, req.arg); errno != 0 {
			_ = master.Close()
			return nil, nil, os.NewSyscallError("ioctl", errno)
		}
	}
	slave, err = os.OpenFile(unix.ByteSliceToString(name[:]), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}
