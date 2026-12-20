//go:build unix

package automation

import (
	"os"
	"os/exec"
	"syscall"
)

// setProcessGroup starts cmd in a new process group, so that stopping it
// reaches the children it spawned.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		// ESRCH just means the group is already gone; there is nothing
		// else to do if the kill fails.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// exitCode reports a signalled command as 128 plus the signal, like shells do.
func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
