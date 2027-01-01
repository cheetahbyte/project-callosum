package hooks

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/axon/internal/tools/bash"
)

const (
	maxOutput = 1 << 20
	// waitDelay bounds the wait for pipes held by a process that outlived
	// the hook, or that left its group.
	waitDelay = time.Second
)

type output struct {
	stdout, stderr string
	code           int // -1: timed out, failed to start, or cancelled
}

// execute runs one handler in its own process group. At the timeout, or when
// ctx ends, the whole group is killed and the handler counts as having
// returned nothing.
func execute(ctx context.Context, h handler, cwd, projectDir string, input []byte, timeout time.Duration) output {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	expand := func(s string) string { return strings.ReplaceAll(s, "${CLAUDE_PROJECT_DIR}", projectDir) }
	var cmd *exec.Cmd
	if h.Args != nil {
		args := make([]string, len(h.Args))
		for i, a := range h.Args {
			args[i] = expand(a)
		}
		cmd = exec.CommandContext(ctx, expand(*h.Command), args...) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	} else {
		cmd = exec.CommandContext(ctx, "bash", "-c", *h.Command) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	}
	cmd.Dir = cwd
	cmd.Env = bash.Environ(map[string]string{"CLAUDE_PROJECT_DIR": projectDir})
	cmd.Stdin = bytes.NewReader(input)
	stdout, stderr := &capped{}, &capped{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		bash.KillGroup(cmd.Process.Pid)
		return nil
	}
	cmd.WaitDelay = waitDelay
	if err := cmd.Start(); err != nil {
		return output{code: -1}
	}
	err := cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		// The hook exited but something it started still holds its output.
		// Only the group is signalled: the leader's pid is already reaped.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if ctx.Err() != nil || cmd.ProcessState == nil {
		return output{code: -1}
	}
	return output{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// capped keeps the first maxOutput bytes written to it.
type capped struct{ bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	if room := maxOutput - c.Len(); room > 0 {
		c.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}
