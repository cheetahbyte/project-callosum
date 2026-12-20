//go:build !darwin && !linux

package terminal

import "syscall"

// Terminal is unsupported on this system: input is read as plain lines.
type Terminal struct{}

// OpenTerminal returns nil on this system.
func OpenTerminal(int) *Terminal { return nil }

// IsTerminal reports false on this system.
func IsTerminal(int) bool { return false }

// Quiet does nothing on this system.
func (*Terminal) Quiet() {}

// Ready does nothing on this system.
func (*Terminal) Ready() {}

// Restore does nothing on this system.
func (*Terminal) Restore() {}

func ownGroup() *syscall.SysProcAttr { return nil }
