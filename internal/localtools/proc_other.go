//go:build !unix

package localtools

import (
	"os"
	"os/exec"
)

// Native Workspaces cannot be opened here, because the writer slot is not
// supported; these keep the package building.

func setProcessGroup(*exec.Cmd) {}

func killProcessGroup(*exec.Cmd) {}

func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
