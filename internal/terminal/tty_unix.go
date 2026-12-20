//go:build darwin || linux

package terminal

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// Terminal is the session's input terminal. A nil *Terminal (input is not
// a terminal) ignores every call.
type Terminal struct {
	fd    int
	saved unix.Termios
}

// OpenTerminal returns the terminal on fd and remembers its settings, or
// nil if fd is not a terminal.
func OpenTerminal(fd int) *Terminal {
	t, err := unix.IoctlGetTermios(fd, getTermios)
	if err != nil {
		return nil
	}
	return &Terminal{fd: fd, saved: *t}
}

// IsTerminal reports whether fd is a terminal.
func IsTerminal(fd int) bool {
	_, err := unix.IoctlGetTermios(fd, getTermios)
	return err == nil
}

// Quiet stops echoing input while a run works. Line editing and signals
// stay on, so Ctrl-C still raises SIGINT.
func (t *Terminal) Quiet() {
	if t == nil {
		return
	}
	quiet := t.saved
	quiet.Lflag &^= unix.ECHO | unix.ECHONL
	_ = unix.IoctlSetTermios(t.fd, setTermios, &quiet)
}

// Ready discards input typed while the run worked and restores the saved
// settings.
func (t *Terminal) Ready() {
	if t == nil {
		return
	}
	saved := t.saved
	_ = unix.IoctlSetTermios(t.fd, setTermiosFlush, &saved)
}

// Restore restores the saved settings.
func (t *Terminal) Restore() {
	if t == nil {
		return
	}
	saved := t.saved
	_ = unix.IoctlSetTermios(t.fd, setTermios, &saved)
}

// ownGroup starts a child in its own process group, so that the terminal's
// Ctrl-C reaches only the session, which forwards it.
func ownGroup() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }
