//go:build unix

package localtools

import (
	"context"
	"os"
	"os/exec"
	"syscall"
)

// group is a process group that does not outlive this process. Its leader
// is a guard that waits for end of file on a pipe whose only write end this
// process holds, so when this process dies, however it dies, the guard
// kills the group. The guard also keeps the group's ID from being reused
// until kill reaps it.
type group struct {
	guard    *exec.Cmd
	lifeline *os.File
}

// guardScript reads nothing until the pipe closes, then kills its own group.
const guardScript = "read _; kill -s KILL 0"

func startGroup(ctx context.Context) (*group, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// The guard must outlive cancellation: kill stops it with its group.
	guard := exec.CommandContext(context.WithoutCancel(ctx), shellPath, "-c", guardScript)
	guard.Dir, guard.Env, guard.Stdin = "/", []string{}, r
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = guard.Start()
	_ = r.Close() // the guard holds its own copy
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	return &group{guard: guard, lifeline: w}, nil
}

// join starts cmd in g; cancellation kills the whole group.
func (g *group) join(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: g.guard.Process.Pid}
	cmd.Cancel = func() error {
		g.signal()
		return nil
	}
}

func (g *group) signal() {
	// ESRCH just means the group is already gone; there is nothing else to
	// do if the kill fails. The unreaped guard keeps the ID ours.
	_ = syscall.Kill(-g.guard.Process.Pid, syscall.SIGKILL)
}

// kill kills every process left in g and reaps the guard.
func (g *group) kill() {
	g.signal()
	_ = g.lifeline.Close()
	_ = g.guard.Wait() // killed by the signal
}

// exitCode reports a signalled shell as 128 plus the signal, like shells do.
func exitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
