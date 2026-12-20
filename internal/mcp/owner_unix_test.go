//go:build unix

package mcp

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Environment of the owner process that TestServerDiesWithItsOwner starts
// and kills: the fifos its server uses.
const (
	ownerAliveEnv   = "CALLOSUM_TEST_MCP_OWNER_ALIVE"
	ownerReleaseEnv = "CALLOSUM_TEST_MCP_OWNER_RELEASE"
)

// stubbornServer completes the handshake with no tools, then never reads
// its input again: a background child in its process group and the server
// itself hold the write end of the alive fifo until the release fifo is
// opened, whatever happens to their input. The child writes one byte once
// both run.
const stubbornServer = `read _
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}'
read _
read _
echo '{"jsonrpc":"2.0","id":2,"result":{"tools":[]}}'
exec 3>"$ALIVE" </dev/null
(echo >&3; read _ <"$RELEASE") &
wait`

// TestServerOwnerProcess is the owner process of TestServerDiesWithItsOwner:
// it starts the stubborn server and waits to be killed.
func TestServerOwnerProcess(t *testing.T) {
	alive := os.Getenv(ownerAliveEnv)
	if alive == "" {
		t.Skip("run only as the owner process of TestServerDiesWithItsOwner")
	}
	c := New(Definition{
		Name: "stubborn", Command: []string{"/bin/sh", "-c", stubbornServer},
		Env:          []string{"ALIVE=" + alive, "RELEASE=" + os.Getenv(ownerReleaseEnv)},
		StartTimeout: 10 * time.Second, CallTimeout: 10 * time.Second,
	})
	defer c.Close()
	if r := handle(t, c, ToolList, `{}`); r.Status != StatusOK {
		t.Fatalf("report = %+v", r)
	}
	time.Sleep(time.Minute)
	t.Fatal("the owner was not killed")
}

// TestServerDiesWithItsOwner kills the process that owns a running server
// which ignores its input and has a child in its process group. Neither
// may outlive the owner: the alive fifo's reader sees end of file once
// every holder of its write end is gone.
func TestServerDiesWithItsOwner(t *testing.T) {
	dir := t.TempDir()
	alive, release := filepath.Join(dir, "alive"), filepath.Join(dir, "release")
	for _, f := range []string{alive, release} {
		if err := syscall.Mkfifo(f, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	running, gone := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		// Lets survivors, if any, exit, and a reader still waiting for the
		// server return; ENXIO where nobody waits.
		for _, fifo := range []string{release, alive} {
			if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil { //nolint:gosec // The test's own fifos.
				_ = f.Close()
			}
		}
		select {
		case <-gone:
		case <-time.After(5 * time.Second):
			t.Error("the server did not exit after its release")
		}
	})
	go func() {
		defer close(gone)
		f, err := os.Open(alive) //nolint:gosec // The test's own fifo.
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = f.Close() }()
		if n, _ := f.Read(make([]byte, 1)); n == 1 {
			close(running)
		}
		_, _ = io.Copy(io.Discard, f)
	}()

	owner := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestServerOwnerProcess$") //nolint:gosec // Re-executes this test binary with fixture arguments only.
	owner.Env = append(os.Environ(), ownerAliveEnv+"="+alive, ownerReleaseEnv+"="+release)
	var out strings.Builder
	owner.Stdout, owner.Stderr = &out, &out
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- owner.Wait() }()
	select {
	case <-running:
	case err := <-exited:
		t.Fatalf("the owner exited before its server ran: %v\n%s", err, out.String())
	case <-time.After(20 * time.Second):
		_ = owner.Process.Kill()
		t.Fatalf("the server never ran; owner: %v\n%s", <-exited, out.String())
	}
	if err := owner.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	err := <-exited
	if ws, ok := owner.ProcessState.Sys().(syscall.WaitStatus); !ok || ws.Signal() != syscall.SIGKILL {
		t.Fatalf("the owner was not killed: %v\n%s", err, out.String())
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-gone:
	case <-ctx.Done():
		t.Fatal("the server and its child still run after their owner was killed")
	}
}
