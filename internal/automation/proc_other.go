//go:build !unix

package automation

import (
	"os"
	"os/exec"
)

// The writer slot is not supported here, so dispatch refuses before any
// launch; these keep the package building.

func setProcessGroup(*exec.Cmd) {}

func killProcessGroup(*exec.Cmd) {}

func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
