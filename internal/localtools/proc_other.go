//go:build !unix

package localtools

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

// Native Workspaces cannot be opened here, because the writer slot is not
// supported; these keep the package building.

type group struct{}

func startGroup(context.Context) (*group, error) {
	return nil, errors.New("process groups are not supported")
}

func (*group) join(*exec.Cmd) {}

func (*group) kill() {}

func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
