//go:build !unix

package automation

import (
	"os"
	"os/exec"
)

func setProcessGroup(*exec.Cmd) {}

func killProcessGroup(*exec.Cmd) {}

func exitCode(ps *os.ProcessState) int { return ps.ExitCode() }
