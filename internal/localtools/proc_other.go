//go:build !unix

package localtools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Native Workspaces cannot be opened here, because the writer slot is not
// supported; these keep the package building.

// Group is a process group; it cannot be started on this platform.
type Group struct{}

// StartGroup fails: process groups are not supported here.
func StartGroup(context.Context) (*Group, error) {
	return nil, errors.New("process groups are not supported")
}

// Join does nothing.
func (*Group) Join(*exec.Cmd) {}

// Signal does nothing.
func (*Group) Signal(syscall.Signal) {}

// Kill does nothing.
func (*Group) Kill() {}

// ExitCode returns the exit code of ps.
func ExitCode(ps *os.ProcessState) int { return ps.ExitCode() }
