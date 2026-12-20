//go:build unix

package mcp

import (
	"os"
	"os/exec"
	"syscall"
)

// supported reports whether stdio servers can be launched here.
func supported() error { return nil }

// checkOwner refuses a definition file that the invoking user does not
// own or that its group or others can write.
func checkOwner(info os.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return refuse("the file is not owned by the invoking user")
	}
	if info.Mode().Perm()&0o022 != 0 {
		return refuse("the file is writable by its group or by others; remove that access (chmod go-w)")
	}
	return nil
}

// group is the process group of a server, which does not outlive this
// process. Its leader is a guard that waits for end of file on a pipe
// whose only write end this process holds, so when this process dies,
// however it dies, the guard kills the group, even if the server ignores
// its input. The guard also keeps the group's ID from being reused until
// kill reaps it, so signals never reach an unrelated group.
type group struct {
	guard    *exec.Cmd
	lifeline *os.File
}

// guardScript reads nothing until the pipe closes, then kills its own group.
const guardScript = "read _; kill -s KILL 0"

func startGroup() (*group, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	// The guard lives until kill, not until any context ends.
	guard := exec.Command("/bin/sh", "-c", guardScript) //nolint:noctx // kill ends it with its group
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
	// ESRCH just means the group is already gone. The unreaped guard
	// keeps the ID ours.
	_ = syscall.Kill(-g.guard.Process.Pid, syscall.SIGKILL)
}

// kill kills every process left in g and reaps the guard. g must not be
// used afterwards.
func (g *group) kill() {
	g.signal()
	_ = g.lifeline.Close()
	_ = g.guard.Wait() // killed by the signal
}
