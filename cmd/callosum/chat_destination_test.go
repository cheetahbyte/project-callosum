//go:build darwin || linux

package main

import (
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func pairSessionComputer(t *testing.T, home, guest string) string {
	t.Helper()
	state := filepath.Join(home, "computers")
	if err := os.MkdirAll(state, 0700); err != nil {
		t.Fatal(err)
	}
	hub, err := computer.OpenHub(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	var lc net.ListenConfig
	tcp, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	addr := tcp.Addr().String()
	var group sync.WaitGroup
	t.Cleanup(func() { cancel(); group.Wait() })
	group.Go(func() { _ = hub.Serve(ctx, tcp) })
	socket, err := lc.Listen(ctx, "unix", filepath.Join(state, control.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	group.Go(func() { _ = control.Serve(ctx, socket, hub, addr) })
	token, err := hub.NewPairing("Mac mini", addr, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	guestState := t.TempDir()
	id, err := computer.Pair(ctx, guestState, token)
	if err != nil {
		t.Fatal(err)
	}
	group.Go(func() {
		_ = computer.RunAgent(ctx, computer.AgentConfig{StateDir: guestState, Native: true, Workspaces: map[string]string{"work": guest}})
	})
	wait, stop := context.WithTimeout(ctx, sessionWait)
	defer stop()
	for {
		for _, c := range hub.Computers() {
			if c.ID == id && c.Connected {
				return id
			}
		}
		select {
		case <-wait.Done():
			t.Fatal("fixture Computer never connected")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestChatDestinationExecutesOnlyOnPairedComputer(t *testing.T) {
	dir, home := workspace(t)
	guest := t.TempDir()
	machine := pairSessionComputer(t, home, guest) + "/work"
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 || n == 2 {
			return calls("", callBlock("mark", "computer_shell", `{"command":"printf x >> ran-here"}`))
		}
		return answer("done", "")
	})
	env := append(gateway.env(), "CALLOSUM_HOME="+home, "HOME="+t.TempDir(), "PATH="+os.Getenv("PATH"))
	startSessionHost(t, dir, env)
	out, diag, status := runChild(t, dir, env, "--machine", machine, "--", "test the build")
	if status != 0 || out != "done" {
		t.Fatalf("first turn: %d %q %s", status, out, diag)
	}
	id := field(t, diag, "conversation=")
	out, diag, status = runChild(t, dir, env, "resume", id, "test again")
	if status != 0 || out != "done" {
		t.Fatalf("second turn: %d %q %s", status, out, diag)
	}
	if got, err := fs.ReadFile(os.DirFS(guest), "ran-here"); err != nil || string(got) != "xx" {
		t.Fatalf("guest output %q: %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran-here")); !os.IsNotExist(err) {
		t.Fatal("command may have run locally")
	}
	c, _, err := client.ForConversation(t.Context(), hostRuntime(), home, id)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseIdleConnections()
	view, err := c.Thread(t.Context(), id)
	if err != nil || len(view.Turns) != 2 || view.Machine != machine {
		t.Fatalf("saved machine %q, want %q; turns=%d, error=%v", view.Machine, machine, len(view.Turns), err)
	}
}
