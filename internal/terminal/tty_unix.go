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

// Width returns the width in cells of the terminal on fd, or 80 if it is
// unknown.
func Width(fd int) int {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 {
		return 80
	}
	return int(ws.Col)
}

// Raw switches off the terminal's line editing and echo, so that every key
// reaches the session as typed. Signals stay on, so Ctrl-C still raises
// SIGINT, and so does output processing. CR is no longer translated to LF,
// so a pasted CR LF stays one line end.
func (t *Terminal) Raw() {
	if t == nil {
		return
	}
	raw := t.saved
	raw.Lflag &^= unix.ICANON | unix.ECHO | unix.ECHONL | unix.IEXTEN
	raw.Lflag |= unix.NOFLSH // Ctrl-C must not discard unread keys.
	raw.Iflag &^= unix.ICRNL | unix.INLCR | unix.IGNCR
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	_ = unix.IoctlSetTermios(t.fd, setTermios, &raw)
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
