//go:build unix

package localtools

import (
	"context"
	"os"
	"os/exec"
	"syscall"
)

// Group is a process group that does not outlive this process. Its leader
// is a guard that waits for end of file on a pipe whose only write end this
// process holds, so when this process dies, however it dies, the guard
// kills the group. The guard also keeps the group's ID from being reused
// until Kill reaps it. The shell tool and background jobs share it.
type Group struct {
	guard    *exec.Cmd
	lifeline *os.File
}

// guardScript reads nothing until the pipe closes, then kills its own
// group. It ignores SIGTERM, so that asking the group to end (Signal) does
// not disarm it.
const guardScript = "trap '' TERM; read _; kill -s KILL 0"

func StartGroup(ctx context.Context) (*Group, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// The guard must outlive cancellation: Kill stops it with its group.
	guard := exec.CommandContext(context.WithoutCancel(ctx), shellPath, "-c", guardScript)
	guard.Dir, guard.Env, guard.Stdin = "/", []string{}, r
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = guard.Start()
	_ = r.Close()
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	return &Group{guard: guard, lifeline: w}, nil
}

// Join makes cmd, which is not yet started and was made with a context,
// start in g; cancelling that context kills the whole group.
func (g *Group) Join(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: g.guard.Process.Pid}
	cmd.Cancel = func() error {
		g.Signal(syscall.SIGKILL)
		return nil
	}
}

func (g *Group) Signal(sig syscall.Signal) {
	// ESRCH just means the group is already gone; there is nothing else to
	// do if the kill fails. The unreaped guard keeps the ID ours.
	_ = syscall.Kill(-g.guard.Process.Pid, sig)
}

func (g *Group) Kill() {
	g.Signal(syscall.SIGKILL)
	_ = g.lifeline.Close()
	_ = g.guard.Wait()
}

// ExitCode reports a signalled command as 128 plus the signal, like shells
// do.
func ExitCode(ps *os.ProcessState) int {
	if ws, ok := ps.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return ps.ExitCode()
}
