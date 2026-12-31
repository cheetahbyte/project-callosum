//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/managed"
)

// hubMachine stands in for accounts and systemd. It runs hubs as their
// definitions say, with the real callosum CLI, as the test's own user.
type hubMachine struct {
	t    *testing.T
	in   *managed.Installation
	hubs map[string]*exec.Cmd
}

func newHubMachine(t *testing.T) *hubMachine {
	t.Helper()
	root, err := filepath.EvalSymlinks(shortHome(t)) // sockets live below it
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "callosum")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", exe, ".") //nolint:gosec // Builds this repository's command into the test's directory.
	if out, buildErr := build.CombinedOutput(); buildErr != nil {
		t.Fatalf("build: %v\n%s", buildErr, out)
	}
	m := &hubMachine{t: t, hubs: map[string]*exec.Cmd{}}
	accounts := map[string]bool{}
	m.in = &managed.Installation{
		ConfigDir: filepath.Join(root, "etc"), StateDir: filepath.Join(root, "var"), UnitDir: root, Executable: exe,
		Lookup: func(account string) (managed.Account, bool, error) {
			known := accounts[account]
			accounts[account] = true // useradd follows
			return managed.Account{UID: os.Getuid(), GID: os.Getgid()}, known, nil
		},
		Run: m.run,
	}
	previous := managedInstallation
	managedInstallation = func(bool) (*managed.Installation, error) { return m.in, nil }
	t.Cleanup(func() {
		managedInstallation = previous
		for service := range m.hubs {
			m.stop(service)
		}
	})
	return m
}

func (m *hubMachine) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	last := args[len(args)-1]
	switch {
	case name == "runuser": // -u ACCOUNT -- COMMAND...
		return exec.CommandContext(ctx, args[3], args[4:]...).Output() //nolint:gosec // The command under test, in the test's directory.
	case name != "systemctl" || !strings.HasPrefix(last, "callosum-computer@"):
		return nil, nil
	}
	switch args[0] {
	case "enable":
		if m.hubs[last] == nil {
			m.start(last)
		}
	case "restart":
		m.stop(last)
		m.start(last)
	case "disable":
		m.stop(last)
	case "show":
		if _, err := os.Stat(filepath.Join(m.in.UnitDir, last)); errors.Is(err, os.ErrNotExist) {
			return []byte("LoadState=not-found\nActiveState=inactive\n"), nil
		}
		if m.hubs[last] == nil {
			return []byte("LoadState=loaded\nActiveState=inactive\n"), nil
		}
		return []byte("LoadState=loaded\nActiveState=active\n"), nil
	}
	return nil, nil
}

func (m *hubMachine) start(service string) {
	m.t.Helper()
	data, err := os.ReadFile(filepath.Join(m.in.UnitDir, service)) //nolint:gosec // The path is inside the test's own directory.
	if err != nil {
		m.t.Fatal(err)
	}
	_, after, _ := strings.Cut(string(data), "\nExecStart=")
	command, _, _ := strings.Cut(after, "\n")
	words := strings.Fields(command)
	cmd := exec.CommandContext(context.WithoutCancel(m.t.Context()), words[0], words[1:]...) //nolint:gosec // The generated definition under test.
	cmd.Env = []string{}
	if err := cmd.Start(); err != nil {
		m.t.Fatal(err)
	}
	m.hubs[service] = cmd
}

func (m *hubMachine) stop(service string) {
	if cmd := m.hubs[service]; cmd != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
		delete(m.hubs, service)
	}
}

func TestServerHubPairsAComputerThatOutlivesReinstallation(t *testing.T) {
	m := newHubMachine(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := ln.Addr().String()
	_ = ln.Close()
	step := func(args ...string) string {
		t.Helper()
		out, diag, code := serverRun(args...)
		if code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, diag)
		}
		return out
	}
	step("init", "--address", "127.0.0.1", "--first-port", "18643")
	step("user", "add", "ada")
	ready := "user=ada state=ready service=callosum-computer@ada.service endpoint=" + endpoint + "\n"
	if out := step("hub", "install", "ada", "--listen", endpoint); out != ready {
		t.Fatalf("install: %s", out)
	}

	token, diag, code := serverRun("hub", "invite", "ada", "mini")
	if code != 0 || strings.Contains(diag, strings.TrimSpace(token)) {
		t.Fatalf("invite exited %d", code)
	}
	if _, err = computer.Pair(t.Context(), t.TempDir(), token); err != nil {
		t.Fatalf("pair: %v", err)
	}

	stale := step("hub", "invite", "ada", "late")
	// Emulate an existing unit after the installer replaces its old helper
	// with a hard link. Restart must still execute the legacy argv unchanged.
	legacy := filepath.Join(m.in.UnitDir, "callosum-computer")
	if err = os.Link(m.in.Executable, legacy); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(m.in.UnitDir, "callosum-computer@ada.service")
	data, err := os.ReadFile(unit) //nolint:gosec // The generated unit in the test's directory.
	if err != nil {
		t.Fatal(err)
	}
	legacyUnit := strings.Replace(string(data), m.in.Executable+" computer hub serve", legacy+" runtime serve", 1)
	if legacyUnit == string(data) {
		t.Fatal("new hub did not use the unified CLI")
	}
	if err = os.WriteFile(unit, []byte(legacyUnit), 0o644); err != nil { //nolint:gosec // Service definitions are world-readable.
		t.Fatal(err)
	}
	if out := step("hub", "restart", "ada"); out != ready {
		t.Errorf("restart: %s", out)
	}
	if _, err = computer.Pair(t.Context(), t.TempDir(), stale); err == nil {
		t.Error("an invitation survived the restart")
	}

	step("hub", "uninstall", "ada")
	if out, _, code := serverRun("hub", "invite", "ada", "mini"); code != 1 || out != "" {
		t.Errorf("an uninstalled hub issued an invitation (exit %d)", code)
	}
	if out := step("hub", "list"); out != "" {
		t.Errorf("list after uninstall: %s", out)
	}
	step("hub", "install", "--listen", endpoint, "ada")
	if out := step("hub", "status", "ada"); out != ready {
		t.Errorf("status: %s", out)
	}
	var inventory []computer.ComputerInfo
	if err = json.Unmarshal([]byte(step("hub", "computers", "ada")), &inventory); err != nil || len(inventory) != 1 || inventory[0].Name != "mini" || inventory[0].Connected {
		t.Fatalf("expected paired but offline guest after reinstall: %+v %v", inventory, err)
	}
	state := filepath.Join(m.in.StateDir, "ada", ".callosum", "computers")
	listed, err := exec.CommandContext(t.Context(), m.in.Executable, "computer", "hub", "computers", "--state", state).Output() //nolint:gosec // The command under test, in the test's directory.
	var computers []computer.ComputerInfo
	if err != nil || json.Unmarshal(listed, &computers) != nil || len(computers) != 1 || computers[0].Name != "mini" {
		t.Errorf("pairings after reinstalling: %s, %v", listed, err)
	}
}

func TestServerHubUsageErrors(t *testing.T) {
	f := newFixtureServer(t)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "install --listen IP:PORT NAME"},
		{[]string{"start", "ada"}, "install --listen IP:PORT NAME"},
		{[]string{"install", "ada"}, "install --listen IP:PORT NAME"},
		{[]string{"install", "--listen", "127.0.0.1:7777"}, "install --listen IP:PORT NAME"},
		{[]string{"install", "ada", "--listen", "127.0.0.1:7777", "extra"}, "install --listen IP:PORT NAME"},
		{[]string{"invite", "ada"}, "invite NAME DEVICE"},
		{[]string{"invite", "ada", "mini", "extra"}, "invite NAME DEVICE"},
		{[]string{"status"}, "status NAME"},
		{[]string{"list", "ada"}, "list"},
		{[]string{"restart"}, "restart NAME"},
		{[]string{"uninstall"}, "uninstall NAME"},
		{[]string{"uninstall", "ada", "--listen", "x"}, "uninstall NAME"},
	} {
		if out, diag, code := serverRun(append([]string{"hub"}, tt.args...)...); code != 2 || out != "" || !strings.HasPrefix(diag, "Usage: callosum server hub "+tt.want+"\n") {
			t.Errorf("%q exited %d: %s%s", tt.args, code, out, diag)
		}
	}
	if _, err := os.Lstat(f.in.ConfigDir); !os.IsNotExist(err) {
		t.Error("a usage error changed the installation")
	}
}
