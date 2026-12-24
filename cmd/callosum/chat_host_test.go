package main

import (
	"bytes"
	"context"
	"os"
	"syscall"

	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestPromptWithoutRunningHostDoesNotStartInference(t *testing.T) {
	model := newScripted(t, func(_ int, _ wire.Request) string { return answer("unexpected standalone inference", usageZero) })
	cmd := exec.CommandContext(t.Context(), sessionBinary(t), "say hello") //nolint:gosec // Runs the CLI built by this test fixture.
	cmd.Dir = t.TempDir()
	cmd.Env = append(model.env(), "CALLOSUM_HOME="+shortHome(t))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "no host is serving") || len(model.requests()) != 0 {
		t.Fatalf("err=%v output=%s provider calls=%d", err, out, len(model.requests()))
	}
}

// startSessionHost runs the real CLI host with the caller's fixture model
// settings. Keep CALLOSUM_HOME short enough for a Unix-domain socket.
func startSessionHost(t *testing.T, workspace string, env []string) {
	t.Helper()
	var home string
	for _, kv := range env {
		if value, ok := strings.CutPrefix(kv, "CALLOSUM_HOME="); ok {
			home = value
		}
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	path, err := client.SocketPath(home, workspace)
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, sessionBinary(t), "host", "serve") //nolint:gosec // Runs the CLI built by this test fixture.
	cmd.Dir, cmd.Env = workspace, env
	var log bytes.Buffer
	cmd.Stderr = &log
	if err := cmd.Start(); err != nil {
		stop()
		t.Fatal(err)
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		defer close(done)
		waitErr = cmd.Wait()
	}()
	t.Cleanup(func() { stop(); <-done })
	ready, cancel := context.WithTimeout(ctx, sessionWait)
	defer cancel()
	c := client.New(path)
	defer c.CloseIdleConnections()
	for {
		if _, err := c.Host(ready); err == nil {
			return
		}
		select {
		case <-done:
			t.Fatalf("host exited: %v\n%s", waitErr, log.String())
		case <-ready.Done():
			t.Fatal("timed out waiting for host at", path)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestPromptHostDetachAttachAndInterrupt(t *testing.T) {
	release := make(chan struct{})
	p := newProvider(t, func(n int, s *liveStream) {
		s.text("running")
		if n == 0 {
			select {
			case <-release:
				s.answer("finished")
			case <-s.r.Context().Done():
			}
		} else {
			s.block()
		}
	})
	dir, env := t.TempDir(), p.env(t)
	startSessionHost(t, dir, env)
	// The re-executed test client uses the production dispatch (without fault injection).
	first := spawn(t, dir, env, "--request-id", "detached", "first")
	first.await(t, "conversation=")
	p.next(0)
	if err := first.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_, diag, code := first.wait(t)
	if code == 0 || !strings.Contains(diag, "stopped observing run") {
		t.Fatalf("code=%d diag=%s", code, diag)
	}
	run := field(t, diag, "run=")
	close(release)
	out, diag, code := runPiped(t, dir, env, "", "host", "attach", run)
	if code != 0 || out != "runningfinished" {
		t.Fatalf("attach: %d %q %s", code, out, diag)
	}
	second := spawn(t, dir, env, "next")
	second.await(t, "conversation=")
	p.next(1)
	if err := second.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	_, diag, code = second.wait(t)
	if code != 130 || !strings.Contains(diag, "outcome=cancelled") || p.count() != 2 {
		t.Fatalf("code=%d diag=%s calls=%d", code, diag, p.count())
	}
}

func startCurrentWorkspaceHost(t *testing.T) {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	startSessionHost(t, dir, os.Environ())
}
