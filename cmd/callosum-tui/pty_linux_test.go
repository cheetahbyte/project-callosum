package main

import (
	"fmt"
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

const getTermios = unix.TCGETS

// settings returns the descriptor to read the terminal's settings from.
// On Linux the master has settings of its own.
func (p *tty) settings() *os.File { return p.slave }

// openPTY opens a pseudo-terminal pair.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	master = os.NewFile(uintptr(fd), "ptmx")
	if err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetUint32(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	return master, openSlave(t, fmt.Sprintf("/dev/pts/%d", n))
}
