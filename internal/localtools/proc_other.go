//go:build !unix

package localtools

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

type Group struct{}

func StartGroup(context.Context) (*Group, error) {
	return nil, errors.New("process groups are not supported")
}

func (*Group) Join(*exec.Cmd) {}

func (*Group) Signal(syscall.Signal) {}

func (*Group) Kill() {}

func ExitCode(ps *os.ProcessState) int { return ps.ExitCode() }
