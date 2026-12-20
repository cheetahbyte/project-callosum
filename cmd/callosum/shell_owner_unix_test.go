//go:build darwin || linux

package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestKilledCommandLeavesNoShellRunning kills the process that owns a
// native shell call while the call runs. The owner cannot stop the shell
// itself then, and the shell and its background child run in their own
// process group, which no signal to the owner reaches; they must still not
// outlive it. They hold the write end of the alive fifo, so its reader
// sees EOF once every one of them is gone; the child blocks opening the
// release fifo until cleanup releases it.
//
// The interactive session runs its turns in its own process, so it owns
// their shells exactly as this one-shot command does and is covered by the
// same guard. The session's turns have no tools yet, so the test uses the
// one-shot command with an explicit --allow-native.
func TestKilledCommandLeavesNoShellRunning(t *testing.T) {
	dir := t.TempDir()
	alive, release := filepath.Join(dir, "alive"), filepath.Join(dir, "release")
	for _, f := range []string{alive, release} {
		if err := syscall.Mkfifo(f, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	running, gone := make(chan struct{}), make(chan struct{})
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
		case <-time.After(sessionWait):
			t.Error("the shell did not exit after its release")
		}
	})
	command := "exec 3>'" + alive + "'; echo >&3; (read _ <'" + release + "') & wait"
	args, _ := json.Marshal(map[string]string{"command": command})
	p := newProvider(t, func(_ int, s *liveStream) {
		s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"c1","name":"shell","args":` + string(args) + `}],"stopReason":"tool_calls"}}`)
	})
	go func() {
		defer close(gone)
		f, err := os.Open(alive) //nolint:gosec // The test's own fifo.
		if err != nil {
			t.Error(err)
			close(running)
			return
		}
		defer func() { _ = f.Close() }()
		_, _ = f.Read(make([]byte, 1)) // the shell runs
		close(running)
		_, _ = io.Copy(io.Discard, f)
	}()

	cmd := exec.CommandContext(t.Context(), sessionBinary(t), "--allow-native", "--", "run it") //nolint:gosec // Runs the binary this package built.
	cmd.Dir, cmd.Env = dir, p.env(t)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-running:
	case <-time.After(sessionWait):
		_ = cmd.Process.Kill()
		t.Fatal("the shell did not start")
	}
	select {
	case <-gone:
		t.Fatal("the shell ended before its owner was killed")
	default:
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || !ws.Signaled() || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("the command was not killed: %v", err)
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("the shell and its child still run after their owner was killed")
	}
}
