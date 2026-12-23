//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/background"
)

// standIn replaces the OS service manager: it runs a job's command as a real
// child process with only the environment a service definition gives it.
type standIn struct {
	t       *testing.T
	jobs    []background.Job
	actions []string
	status  background.Status
	host    *child
	// act, when set, answers every action but status instead.
	act func() (background.Status, error)
}

func useStandIn(t *testing.T) *standIn {
	t.Helper()
	s := &standIn{t: t, status: background.Status{Label: "test.runtime"}}
	original := manageService
	manageService = s.manage
	t.Cleanup(func() { manageService = original })
	return s
}

func (s *standIn) manage(_ context.Context, action string, job background.Job) (background.Status, error) {
	s.jobs, s.actions = append(s.jobs, job), append(s.actions, action)
	if action != "status" && s.act != nil {
		return s.act()
	}
	if action == "stop" || action == "restart" || action == "uninstall" {
		if s.host != nil {
			stopHost(s.t, s.host)
			s.host = nil
		}
	}
	if action == "install" || action == "start" || action == "restart" {
		s.host = spawn(s.t, job.Directory, []string{"CALLOSUM_HOME=" + job.DataDir}, job.Args...)
	}
	if action != "status" {
		s.status.Installed, s.status.Running = action != "uninstall", s.host != nil
	}
	return s.status, nil
}

// inCheckout makes a new checkout and data home those of this process.
func inCheckout(t *testing.T) (ws string, env []string) {
	t.Helper()
	ws, home := t.TempDir(), shortHome(t)
	t.Chdir(ws)
	t.Setenv("CALLOSUM_HOME", home)
	return ws, []string{"CALLOSUM_HOME=" + home}
}

func runtimeAction(t *testing.T, action string) background.Status {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := run([]string{"runtime", action}, &out, &errOut); code != 0 || errOut.Len() != 0 {
		t.Fatalf("runtime %s exited %d: %s", action, code, errOut.String())
	}
	var s background.Status
	if err := json.Unmarshal(out.Bytes(), &s); err != nil {
		t.Fatalf("runtime %s wrote %q: %v", action, out.String(), err)
	}
	return s
}

func refusedAction(t *testing.T, action string, want int) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := run([]string{"runtime", action}, &out, &errOut); code != want || out.Len() != 0 {
		t.Fatalf("runtime %s exited %d, want %d, with %q: %s", action, code, want, out.String(), errOut.String())
	}
	return errOut.String()
}

func TestRuntimeServiceHostsTheCheckout(t *testing.T) {
	useStandIn(t)
	ws, env := inCheckout(t)
	instance := func() string {
		t.Helper()
		_, diag, code := runChild(t, ws, env, "host", "status")
		if code != 0 {
			t.Fatalf("host status exited %d: %s", code, diag)
		}
		return field(t, diag, "instance=")
	}
	on := background.Status{Installed: true, Running: true, Label: "test.runtime"}
	if got := runtimeAction(t, "install"); got != on {
		t.Fatalf("install = %+v", got)
	}
	first := instance() // ordinary clients find it without a flag
	if _, diag, code := runChild(t, ws, env, "host", "list"); code != 1 || !strings.Contains(diag, "remote access is not enabled") {
		t.Errorf("the service allows network clients: %d %s", code, diag)
	}
	if _, diag, code := runChild(t, ws, env, "host", "serve"); code != 1 || !strings.Contains(diag, "another host is already serving") {
		t.Errorf("a second owner exited %d: %s", code, diag)
	}
	if got := runtimeAction(t, "restart"); got != on {
		t.Errorf("restart = %+v", got)
	}
	if instance() == first {
		t.Error("restart returned before the new host answered")
	}
	if got := runtimeAction(t, "stop"); !got.Installed || got.Running {
		t.Errorf("stop = %+v", got)
	}
	if _, diag, code := runChild(t, ws, env, "host", "status"); code != 1 || !strings.Contains(diag, "no host is serving") {
		t.Errorf("after stop: %d %s", code, diag)
	}
	if got := runtimeAction(t, "start"); got != on {
		t.Errorf("start = %+v", got)
	}
	instance()
	if got := runtimeAction(t, "uninstall"); got.Installed || got.Running {
		t.Errorf("uninstall = %+v", got)
	}
	// The foreground command works as before.
	host, _ := served(t, ws, env)
	stopHost(t, host)
}

func TestRuntimeServiceRefusesAForegroundHost(t *testing.T) {
	s := useStandIn(t)
	ws, env := inCheckout(t)
	host, _ := served(t, ws, env)
	for _, action := range []string{"install", "start", "restart"} {
		if diag := refusedAction(t, action, 1); !strings.Contains(diag, "already serves this checkout") {
			t.Errorf("%s: %s", action, diag)
		}
	}
	// It is not reported as the service, and stopping the service spares it.
	if got := runtimeAction(t, "status"); got.Installed || got.Running {
		t.Errorf("status = %+v", got)
	}
	runtimeAction(t, "stop")
	if _, diag, code := runChild(t, ws, env, "host", "status"); code != 0 {
		t.Errorf("the foreground host is gone: %s", diag)
	}
	if slices.Contains(s.actions, "install") || slices.Contains(s.actions, "start") || slices.Contains(s.actions, "restart") {
		t.Errorf("the service was changed: %v", s.actions)
	}
	stopHost(t, host)
}

func TestRuntimeServiceIdentity(t *testing.T) {
	s := useStandIn(t)
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(shortHome(t))
	if err != nil {
		t.Fatal(err)
	}
	links := t.TempDir()
	for name, target := range map[string]string{"ws": ws, "base": base} {
		if err := os.Symlink(target, filepath.Join(links, name)); err != nil {
			t.Fatal(err)
		}
	}
	home := filepath.Join(base, "data")
	t.Chdir(filepath.Join(links, "ws"))
	t.Setenv("PWD", filepath.Join(links, "ws"))
	t.Setenv("CALLOSUM_HOME", filepath.Join(links, "base", "data"))
	t.Setenv("SOMA_TOKEN", "secret-sentinel")
	runtimeAction(t, "status")
	if _, err := os.Lstat(home); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("status created the data directory: %v", err)
	}
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	runtimeAction(t, "status")
	for _, job := range s.jobs {
		if job.Role != background.RoleRuntime || job.Directory != ws || job.DataDir != home ||
			!filepath.IsAbs(job.Executable) || !slices.Equal(job.Args, []string{"host", "serve"}) {
			t.Errorf("job = %+v", job)
		}
	}
}

func TestRuntimeServiceFailures(t *testing.T) {
	s := useStandIn(t)
	inCheckout(t)
	s.act = func() (background.Status, error) { return s.status, errors.New("manager refused") }
	for _, action := range []string{"install", "stop", "uninstall"} {
		if diag := refusedAction(t, action, 1); !strings.Contains(diag, "manager refused") {
			t.Errorf("%s: %s", action, diag)
		}
	}
	// The manager accepts the job, but no host comes up; Ctrl-C ends the wait.
	s.act = func() (background.Status, error) {
		return background.Status{Installed: true, Running: true}, syscall.Kill(os.Getpid(), syscall.SIGINT)
	}
	if diag := refusedAction(t, "install", 130); !strings.Contains(diag, "the service was changed") {
		t.Errorf("interrupted install: %s", diag)
	}
	t.Setenv("CALLOSUM_HOME", "relative")
	if diag := refusedAction(t, "status", 1); !strings.Contains(diag, "CALLOSUM_HOME must be absolute") {
		t.Errorf("relative data directory: %s", diag)
	}
}

func TestRuntimeServiceUsage(t *testing.T) {
	s := useStandIn(t)
	for _, args := range [][]string{{}, {"sentinel"}, {"install", "sentinel"}, {"--listen", "sentinel", "install"}, {"install", "--listen", "sentinel"}} {
		var out, errOut bytes.Buffer
		code := run(append([]string{"runtime"}, args...), &out, &errOut)
		if code != 2 || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "Usage: callosum runtime") || strings.Contains(errOut.String(), "sentinel") {
			t.Errorf("%q: %d %q %q", args, code, out.String(), errOut.String())
		}
	}
	if len(s.actions) != 0 {
		t.Errorf("misuse reached the service manager: %v", s.actions)
	}
}
