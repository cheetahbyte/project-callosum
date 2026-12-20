//go:build !darwin && !linux

package terminal

import "syscall"

// Terminal is unsupported on this system: input is read as plain lines.
type Terminal struct{}

// OpenTerminal returns nil on this system.
func OpenTerminal(int) *Terminal { return nil }

// IsTerminal reports false on this system.
func IsTerminal(int) bool { return false }

// Width returns 80 on this system.
func Width(int) int { return 80 }

// Raw does nothing on this system.
func (*Terminal) Raw() {}

// Restore does nothing on this system.
func (*Terminal) Restore() {}

func ownGroup() *syscall.SysProcAttr { return nil }
