//go:build darwin || linux

package main

import (
	"os/exec"
	"syscall"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
)

func TestDesktopRuntimeStartsOnceAndSurvivesItsLauncher(t *testing.T) {
	dir, env := inCheckout(t)
	bin := sessionBinary(t)
	canonical, err := hostRuntime().Workspace()
	if err != nil {
		t.Fatal(err)
	}
	path, err := socketPath(hostRuntime(), "")
	if err != nil {
		t.Fatal(err)
	}
	c := client.New(path)
	defer c.CloseIdleConnections()
	ensure := func() string {
		cmd := exec.CommandContext(t.Context(), bin, "runtime", "ensure")
		cmd.Dir, cmd.Env = dir, env
		if output, runErr := cmd.CombinedOutput(); runErr != nil {
			t.Fatalf("ensure: %s %v", output, runErr)
		}
		info, readErr := c.Host(t.Context())
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !info.Durable || info.Workspace != canonical {
			t.Fatalf("wrong host: %+v", info)
		}
		return info.InstanceID
	}
	id := ensure()
	defer func() {
		if info, readErr := c.Host(t.Context()); readErr == nil && info.InstanceID == id && info.PID > 1 {
			_ = syscall.Kill(info.PID, syscall.SIGTERM)
		}
	}()
	if ensure() != id {
		t.Fatal("second launch replaced the active host")
	}
}

func TestFirstDesktopAssistantMessageStartsMissingHost(t *testing.T) {
	soma := somatest.New(t)
	soma.Prefer("ada", somatest.Preferences{Upstream: "ada-upstream", Model: "ada-model"})
	m := newLocalMac(t, "CALLOSUM_DESKTOP_RUNTIME=1")
	_, code := m.connecting([]string{"soma", "connect", soma.URL}, func(_ *exec.Cmd, shown string) { soma.Approve(shownCode.FindString(shown), "ada") })
	if code != 0 {
		t.Fatal("could not connect test account")
	}
	out, diag, code := m.run("assistant", "create", "callo")
	if code != 0 {
		t.Fatalf("create: %s", diag)
	}
	id := field(t, out, "assistant=")
	ws, err := runtimeIn(m.home, m.dir).Workspace()
	if err != nil {
		t.Fatal(err)
	}
	path, err := client.SocketPath(m.home, ws)
	if err != nil {
		t.Fatal(err)
	}
	c := client.New(path)
	defer c.CloseIdleConnections()
	defer func() {
		if info, readErr := c.Host(t.Context()); readErr == nil && info.Workspace == ws && info.PID > 1 {
			_ = syscall.Kill(info.PID, syscall.SIGTERM)
		}
	}()
	out, diag, code = m.run("assistant", "chat", id, "Hello")
	if code != 0 || out != "Hello ada." {
		t.Fatalf("first message: status %d, output %q, diagnostic %q", code, out, diag)
	}
	if _, err = c.Host(t.Context()); err != nil {
		t.Fatalf("host after chat: %v", err)
	}
}
