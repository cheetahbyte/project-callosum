//go:build darwin || linux

package terminal

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestKilledCommandLeavesNoShellRunning stops the command from inside a
// native shell call, so that it cannot react to the interrupt and is killed
// after the grace period. The shell and its background child, which run in
// their own process group, must not outlive it. They hold the write end of
// the alive fifo, so its reader sees EOF once every one of them is gone;
// the child blocks opening the release fifo until cleanup releases it.
//
// Turns never carry a tool flag (see turnArgs), so the test starts the
// command the way the transport does but with an explicit --allow-native,
// which the one-shot command still requires for a shell.
func TestKilledCommandLeavesNoShellRunning(t *testing.T) {
	dir := t.TempDir()
	alive, release := filepath.Join(dir, "alive"), filepath.Join(dir, "release")
	for _, f := range []string{alive, release} {
		if err := syscall.Mkfifo(f, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stopped, gone := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		// Lets a surviving child, if any, exit, and a reader still waiting
		// for the shell return; ENXIO where nobody waits.
		for _, fifo := range []string{release, alive} {
			if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil { //nolint:gosec // The test's own fifos.
				_ = f.Close()
			}
		}
		select {
		case <-gone:
		case <-time.After(wait):
			t.Error("the shell did not exit after its release")
		}
	})
	command := "exec 3>'" + alive + "'; kill -s STOP $PPID; echo >&3; (read _ <'" + release + "') & wait"
	args, _ := json.Marshal(map[string]string{"command": command})
	p := newProvider(t, func(_ int, s *stream) {
		s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"c1","name":"shell","args":` + string(args) + `}],"stopReason":"tool_calls"}}`)
	})
	p.setenv(t)

	go func() {
		defer close(gone)
		f, err := os.Open(alive) //nolint:gosec // The test's own fifo.
		if err != nil {
			t.Error(err)
			close(stopped)
			return
		}
		defer func() { _ = f.Close() }()
		_, _ = f.Read(make([]byte, 1)) // the command is stopped
		close(stopped)
		_, _ = io.Copy(io.Discard, f)
	}()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-stopped
		cancel()
	}()
	cmd := (&CLI{Path: callosumBin, Grace: 200 * time.Millisecond}).command(ctx, dir, []string{"--allow-native", "--", "run it"})
	err := cmd.Run()
	if cmd.ProcessState == nil {
		t.Fatalf("the command did not run: %v", err)
	}
	ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("the command was not killed after the grace period: %v", err)
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the shell and its child still run after their command was killed")
	}
}
