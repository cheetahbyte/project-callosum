//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/managed"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// fixtureServer is an installation in temporary directories. It stands in
// for the account database and systemd, but runs what the generated service
// definitions say as real processes, all as the test's own OS user.
type fixtureServer struct {
	t        *testing.T
	in       *managed.Installation
	accounts map[string]bool
	hosts    map[string]*child // by service
}

func newFixtureServer(t *testing.T) *fixtureServer {
	t.Helper()
	root := shortHome(t) // sockets live below it
	exe, err := filepath.EvalSymlinks(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	f := &fixtureServer{t: t, accounts: map[string]bool{}, hosts: map[string]*child{}}
	f.in = &managed.Installation{
		ConfigDir: filepath.Join(root, "etc"), StateDir: filepath.Join(root, "var"), UnitDir: root,
		Executable: exe, Run: f.run, Lookup: f.lookup,
	}
	previous := managedInstallation
	managedInstallation = func(bool) (*managed.Installation, error) { return f.in, nil }
	t.Cleanup(func() { managedInstallation = previous })
	return f
}

func (f *fixtureServer) lookup(account string) (managed.Account, bool, error) {
	return managed.Account{UID: os.Getuid(), GID: os.Getgid()}, f.accounts[account], nil
}

func (f *fixtureServer) run(_ context.Context, name string, args ...string) ([]byte, error) {
	last := args[len(args)-1]
	switch {
	case name == "useradd":
		f.accounts[last] = true
	case name == "systemctl" && args[0] == "enable":
		f.start(last)
	case name == "systemctl" && args[0] == "show":
		if f.hosts[last] == nil {
			return []byte("LoadState=loaded\nActiveState=inactive\nSubState=dead\n"), nil
		}
		return []byte("LoadState=loaded\nActiveState=active\nSubState=running\n"), nil
	case name == "runuser":
		// runuser -u ACCOUNT -- env KEY=VALUE... EXECUTABLE ARG...
		i := slices.Index(args, f.in.Executable)
		out, diag, code := runChild(f.t, "/", args[4:i], args[i+1:]...)
		if code != 0 {
			return nil, errors.New(diag)
		}
		return []byte(out), nil
	}
	return nil, nil
}

// start runs a service as its definition says and waits until it serves.
func (f *fixtureServer) start(service string) {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.in.UnitDir, service)) //nolint:gosec // The path is inside the test's own directory.
	if err != nil {
		f.t.Fatal(err)
	}
	var dir string
	var env, command []string
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "WorkingDirectory":
			dir = value
		case "Environment":
			env = append(env, value)
		case "ExecStart":
			command = strings.Fields(value)
		}
	}
	h := spawn(f.t, dir, env, command[1:]...)
	h.await(f.t, "host remote serving https://")
	f.hosts[service] = h
}

func serverRun(args ...string) (stdout, stderr string, code int) {
	var out, diag bytes.Buffer
	code = serverCommand(args, &out, &diag)
	return out.String(), diag.String(), code
}

func TestServerProvisionsTwoIndependentRuntimes(t *testing.T) {
	f := newFixtureServer(t)
	for _, args := range [][]string{{"init", "--address", "127.0.0.1", "--first-port", "18543"}, {"user", "add", "ada"}, {"user", "add", "ben"}} {
		if _, diag, code := serverRun(args...); code != 0 {
			t.Fatalf("%v exited %d: %s", args, code, diag)
		}
	}
	out, diag, code := serverRun("status")
	if code != 0 || strings.Count(out, "state=ready") != 2 {
		t.Fatalf("status exited %d:\n%s%s", code, out, diag)
	}

	enrollments := map[string]remote.Enrollment{}
	for _, name := range []string{"ada", "ben"} {
		home := filepath.Join(f.in.StateDir, name)
		env := []string{"HOME=" + home, "CALLOSUM_HOME=" + filepath.Join(home, ".callosum")}
		// The operator guide creates assistants this way while the service runs.
		if _, diag, code := runChild(t, "/", env, "assistant", "create", name+"-helper"); code != 0 {
			t.Fatalf("create: %s", diag)
		}
		text, inviteErr, code := serverRun("invite", name, "mac")
		if code != 0 || strings.Contains(inviteErr, strings.TrimSpace(text)) {
			t.Fatalf("invite %s exited %d", name, code)
		}
		invitation, err := remote.ParseInvitation(text)
		if err != nil {
			t.Fatal(err)
		}
		if enrollments[name], err = invitation.Redeem(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	assistants := func(e remote.Enrollment) (string, error) {
		c, err := client.NewRemote("https://"+e.Address, e)
		if err != nil {
			return "", err
		}
		defer c.CloseIdleConnections()
		view, err := c.Assistants(t.Context())
		var names []string
		for _, a := range view.Assistants {
			names = append(names, a.Name)
		}
		return strings.Join(names, " "), err
	}
	for name, e := range enrollments {
		if got, err := assistants(e); err != nil || got != name+"-helper" {
			t.Errorf("%s's client sees %q, %v", name, got, err)
		}
	}
	crossed := enrollments["ben"]
	crossed.Token = enrollments["ada"].Token
	if got, err := assistants(crossed); err == nil {
		t.Errorf("ben's runtime accepted ada's client: %q", got)
	}

	stopHost(t, f.hosts["callosum-ada.service"])
	delete(f.hosts, "callosum-ada.service")
	if out, _, _ := serverRun("status"); !strings.Contains(out, "user=ada state=stopped") || !strings.Contains(out, "user=ben state=ready") {
		t.Errorf("status after stopping ada:\n%s", out)
	}
	if out, _, code := serverRun("invite", "ada", "phone"); code != 1 || out != "" {
		t.Errorf("a stopped runtime issued an invitation (exit %d)", code)
	}
	if _, err := assistants(enrollments["ben"]); err != nil {
		t.Errorf("ben's client failed after ada's service stopped: %v", err)
	}
	stopHost(t, f.hosts["callosum-ben.service"])
}

func TestServerUsageErrorsProvisionNothing(t *testing.T) {
	f := newFixtureServer(t)
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, "init --address TAILSCALE_IP [--first-port PORT]"},
		{[]string{"start"}, "init --address TAILSCALE_IP [--first-port PORT]"},
		{[]string{"init"}, "init --address TAILSCALE_IP [--first-port PORT]"},
		{[]string{"init", "127.0.0.1"}, "init --address TAILSCALE_IP [--first-port PORT]"},
		{[]string{"init", "--address", "127.0.0.1", "extra"}, "init --address TAILSCALE_IP [--first-port PORT]"},
		{[]string{"user"}, "user add NAME"},
		{[]string{"user", "add"}, "user add NAME"},
		{[]string{"user", "remove", "ada"}, "user add NAME"},
		{[]string{"user", "add", "ada", "ben"}, "user add NAME"},
		{[]string{"user", "add", " "}, "user add NAME"},
		{[]string{"status", "ada"}, "status"},
		{[]string{"invite", "ada"}, "invite NAME DEVICE"},
		{[]string{"invite", "ada", "mac", "extra"}, "invite NAME DEVICE"},
	} {
		if out, diag, code := serverRun(tt.args...); code != 2 || out != "" || !strings.HasPrefix(diag, "Usage: callosum server "+tt.want+"\n") {
			t.Errorf("%q exited %d: %s%s", tt.args, code, out, diag)
		}
	}
	if _, err := os.Lstat(f.in.ConfigDir); !os.IsNotExist(err) {
		t.Error("a usage error created the installation")
	}
	if out, _, code := serverRun("--help"); code != 0 || !strings.Contains(out, "Usage: callosum server init") {
		t.Errorf("help exited %d", code)
	}
}
