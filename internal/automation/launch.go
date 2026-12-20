package automation

import (
	"context"
	"io"
	"os/exec"
	"sync"
	"time"
)

// waitDelay bounds how long a reap waits for descendants that keep the
// output pipes open.
const waitDelay = 2 * time.Second

// launch starts the bound command once and reaps it. The command gets the
// literal argument vector, the bound cwd, /dev/null as stdin and an empty
// environment; there is no shell and no PATH lookup. Its process group is
// killed on cancellation, on timeout and after it exits, so that nothing in
// the group outlives settlement; descendants that left the group may survive.
func (r *run) launch(ctx context.Context) Outcome {
	// Running this exact command is the purpose of the grant on this
	// invocation. exec.Cmd is built directly so that nothing is looked up.
	cmd := &exec.Cmd{
		Path:      r.b.argv[0],
		Args:      r.b.argv,
		Dir:       r.b.Workspace,
		Env:       []string{}, // non-nil: do not inherit the caller's environment
		Stdout:    bounded(r.o.Stdout),
		Stderr:    bounded(r.o.Stderr),
		WaitDelay: waitDelay,
	}
	setProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return Outcome{Disposition: LaunchFailed}
	}
	r.o.Observe(Launched)

	exited := make(chan struct{})
	go func() {
		// The outcome comes from ProcessState; Wait's error only restates a
		// non-zero exit, a signal or the WaitDelay cutoff.
		_ = cmd.Wait()
		close(exited)
	}()
	timeout := time.NewTimer(r.b.Timeout)
	defer timeout.Stop()

	out := Outcome{Launched: true}
	select {
	case <-exited:
	case <-ctx.Done():
		out = r.stopping(ctx, exited)
	case <-timeout.C:
		out.Disposition = TimedOut
		r.o.Observe(Stopping)
	}
	killProcessGroup(cmd)
	<-exited
	if out.Disposition == "" {
		code := exitCode(cmd.ProcessState)
		out.Disposition, out.ExitCode = Exited, &code
	}
	return out
}

// stopping handles a cancellation that arrived after launch. A command that
// has already exited keeps its exit status; otherwise the cancellation is
// committed before the caller signals the process group.
func (r *run) stopping(ctx context.Context, exited <-chan struct{}) Outcome {
	select {
	case <-exited:
		return Outcome{Launched: true}
	default:
	}
	r.o.Observe(Stopping)
	return r.stopped(ctx, true)
}

// bounded forwards the first MaxOutputBytes written to w, then one
// TruncationMarker, and discards the rest so that a chatty command never
// blocks on a full pipe. A failing w also stops forwarding.
func bounded(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return &limited{w: w, left: MaxOutputBytes}
}

type limited struct {
	mu   sync.Mutex
	w    io.Writer
	left int
	done bool
}

func (l *limited) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done {
		return len(p), nil
	}
	n := min(len(p), l.left)
	l.left -= n
	if _, err := l.w.Write(p[:n]); err != nil {
		l.done = true
	} else if n < len(p) {
		l.done = true
		_, _ = io.WriteString(l.w, TruncationMarker) // best effort: output is already cut
	}
	return len(p), nil
}
