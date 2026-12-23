//go:build darwin || linux

package setup

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/background"
	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// services stands in for the service manager. It runs the connector's real
// connections, so that hubs see what an installed service would do.
type services struct {
	t       *testing.T
	current background.Current
	fail    error // of the next installation
	stop    func()
}

func (s *services) update(ctx context.Context, role string, plan func(background.Current) (background.Job, error), commit func(context.Context) error) (background.Status, error) {
	s.t.Helper()
	status := func() background.Status {
		return background.Status{Installed: s.current.Installed, Running: s.current.Running, Label: "fixture"}
	}
	job, err := plan(s.current)
	if err != nil {
		return status(), err
	}
	if role != background.RoleConnector || job.Role != role {
		s.t.Errorf("role %q, job %+v", role, job)
	}
	if err = commit(ctx); err != nil {
		return status(), err
	}
	if err = s.fail; err != nil {
		s.fail = nil
		return status(), err
	}
	s.run(job)
	return status(), nil
}

func (s *services) run(job background.Job) {
	s.t.Helper()
	if s.stop != nil {
		s.stop()
	}
	states, workspaces := split(job.Args)
	ctx, cancel := context.WithCancel(context.Background()) // ends in stop
	done := make(chan error, len(states))
	for _, dir := range states {
		lock, err := computer.LockState(dir) // as 'computer connect' does
		if err != nil {
			s.t.Error(err)
		} else {
			_ = lock.Close()
		}
		go func() {
			done <- computer.RunAgent(ctx, computer.AgentConfig{StateDir: dir, Native: true, Workspaces: workspaces})
		}()
	}
	s.stop = func() {
		cancel()
		for range states {
			if err := <-done; err != nil {
				s.t.Error(err)
			}
		}
		s.stop = nil
	}
	s.current = background.Current{Job: job, Installed: true, Running: true}
}

func split(args []string) (states []string, workspaces map[string]string) {
	workspaces = map[string]string{}
	for pair := range slices.Chunk(args[2:], 2) {
		if pair[0] == "--state" {
			states = append(states, pair[1])
		} else {
			name, path, _ := strings.Cut(pair[1], "=")
			workspaces[name] = path
		}
	}
	return states, workspaces
}

func newServices(t *testing.T) (*services, string) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	s := &services{t: t}
	t.Cleanup(func() {
		if s.stop != nil {
			s.stop()
		}
	})
	return s, home
}

type hub struct {
	*computer.Hub
	addr string
}

func startHub(t *testing.T) hub {
	t.Helper()
	h, err := computer.OpenHub(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background()) // must outlive the connector
	done := make(chan error, 1)
	go func() { done <- h.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return hub{h, ln.Addr().String()}
}

func (h hub) invite(t *testing.T) string {
	t.Helper()
	token, err := h.NewPairing("mini", h.addr, 0)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// serves waits until the hub sees this computer with the workspace.
func (h hub) serves(t *testing.T, workspace string) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		for _, c := range h.Computers() {
			if c.Connected && slices.Contains(c.Capabilities, computer.Capability{Name: computer.CapShell, Workspace: workspace}) {
				return
			}
		}
	}
	t.Fatalf("the runtime does not see workspace %s: %+v", workspace, h.Computers())
}

func noSecret(t *testing.T, text string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		parsed, err := computer.ParsePairingToken(token)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, parsed.Secret) || strings.Contains(text, token) || strings.Contains(text, parsed.PairingID) {
			t.Error("an invitation leaked")
		}
	}
}

func TestSetupConnectsEveryInvitation(t *testing.T) {
	s, home := newServices(t)
	a, b := startHub(t), startHub(t)
	one, two := a.invite(t), b.invite(t)
	status, err := Run(t.Context(), Options{Invitations: []string{one, two, one}, Update: s.update})
	if err != nil || !status.Running {
		t.Fatalf("%+v %v", status, err)
	}
	a.serves(t, "work")
	b.serves(t, "work")
	states, workspaces := split(s.current.Job.Args)
	if len(states) != 2 || workspaces["work"] != filepath.Join(home, "Work") {
		t.Fatalf("job %+v", s.current.Job)
	}
	noSecret(t, strings.Join(s.current.Job.Args, " "), one, two)
	for _, dir := range append(states, workspaces["work"]) {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("%s is not private: %v %v", dir, info, err)
		}
	}
}

// A connector that was installed by hand keeps its paths when a runtime joins.
func TestSetupExtendsACustomConnector(t *testing.T) {
	for _, running := range []bool{true, false} {
		t.Run(fmt.Sprintf("running=%t", running), func(t *testing.T) {
			s, home := newServices(t)
			first, second := startHub(t), startHub(t)
			state, folder := filepath.Join(home, "keys", "from-mac"), filepath.Join(home, "my code")
			if err := os.Mkdir(folder, 0o755); err != nil { //nolint:gosec // an ordinary folder of the user
				t.Fatal(err)
			}
			if _, err := computer.Pair(t.Context(), state, first.invite(t)); err != nil {
				t.Fatal(err)
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			old := background.Job{
				Role: background.RoleConnector, Executable: exe, Directory: home, DriverDir: "/opt/driver",
				Args: []string{"computer", "connect", "--state", state, "--workspace", "code=" + folder},
			}
			s.run(old)
			if !running {
				s.stop()
				s.current.Running = false
			}
			var asked Access
			_, err = Run(t.Context(), Options{
				Invitations: []string{second.invite(t)}, Update: s.update,
				Confirm: func(_ context.Context, a Access) error { asked = a; return nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			first.serves(t, "code")
			second.serves(t, "code")
			job := s.current.Job
			if len(job.Args) != len(old.Args)+2 || !slices.Equal(job.Args[:len(old.Args)], old.Args) || job.DriverDir != old.DriverDir || job.Executable != exe {
				t.Errorf("the old setup changed: %+v", job)
			}
			if !slices.Equal(asked.Existing, []string{first.addr}) || !slices.Equal(asked.New, []string{second.addr}) || asked.Running != running || len(asked.Workspaces) != 1 {
				t.Errorf("the owner was asked about %+v", asked)
			}
			if _, err := os.Stat(filepath.Join(home, "Work")); !os.IsNotExist(err) {
				t.Error("~/Work was created although another folder is shared")
			}
		})
	}
}

func TestSetupDeclinedChangesNothing(t *testing.T) {
	s, home := newServices(t)
	h := startHub(t)
	token := h.invite(t)
	decline := func(context.Context, Access) error { return ErrDeclined }
	if _, err := Run(t.Context(), Options{Invitations: []string{token}, Update: s.update, Confirm: decline}); !errors.Is(err, ErrDeclined) {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 || s.current.Installed || len(h.Computers()) != 0 {
		t.Fatalf("declining left %v %v %+v", files, err, s.current)
	}
	if _, err := Run(t.Context(), Options{Invitations: []string{token}, Update: s.update}); err != nil {
		t.Fatalf("the invitation was used up: %v", err)
	}
}

func TestSetupRepeatsAfterServiceFailure(t *testing.T) {
	s, _ := newServices(t)
	h := startHub(t)
	token := h.invite(t)
	s.fail = errors.New("manager refused")
	_, err := Run(t.Context(), Options{Invitations: []string{token}, Update: s.update})
	if err == nil || !strings.Contains(err.Error(), "pairing succeeded") || !strings.Contains(err.Error(), "manager refused") {
		t.Fatalf("got %v", err)
	}
	noSecret(t, err.Error(), token)
	for range 2 { // finishing it, and repeating a finished setup
		if _, err = Run(t.Context(), Options{Invitations: []string{token}, Update: s.update}); err != nil {
			t.Fatal(err)
		}
		h.serves(t, "work")
		if states, _ := split(s.current.Job.Args); len(states) != 1 || len(h.Computers()) != 1 {
			t.Fatalf("paired again: %v %v", states, h.Computers())
		}
	}
}

func TestSetupKeepsWhatWorkedWhenOneInvitationFails(t *testing.T) {
	s, _ := newServices(t)
	h, other := startHub(t), startHub(t)
	good, used := h.invite(t), other.invite(t)
	if _, err := computer.Pair(t.Context(), t.TempDir(), used); err != nil {
		t.Fatal(err)
	}
	_, err := Run(t.Context(), Options{Invitations: []string{good, used}, Update: s.update})
	if err == nil || !strings.Contains(err.Error(), "invitation 2 of 2") || !strings.Contains(err.Error(), "create a new one") || !strings.Contains(err.Error(), "are saved") {
		t.Fatalf("got %v", err)
	}
	noSecret(t, err.Error(), good, used)
	if s.current.Installed {
		t.Fatal("a partial setup was installed")
	}
	// The saved pairing is not enabled without its invitation.
	if _, err = Run(t.Context(), Options{Invitations: []string{other.invite(t)}, Update: s.update}); err != nil {
		t.Fatal(err)
	}
	if states, _ := split(s.current.Job.Args); len(states) != 1 {
		t.Fatalf("an old key was enrolled: %v", states)
	}
	if _, err = Run(t.Context(), Options{Invitations: []string{good}, Update: s.update}); err != nil {
		t.Fatal(err)
	}
	h.serves(t, "work")
	other.serves(t, "work")
}

func TestSetupUnreachableKeepsTheInvitation(t *testing.T) {
	s, _ := newServices(t)
	h := startHub(t)
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	token, err := h.NewPairing("mini", closed, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(t.Context(), Options{Invitations: []string{token}, Update: s.update})
	if err == nil || !strings.Contains(err.Error(), "was not used") || strings.Contains(err.Error(), closed) || s.current.Installed {
		t.Fatalf("got %v", err)
	}
}

// Obstacles are found while the invitation is still unused.
func TestSetupRefusesBeforePairing(t *testing.T) {
	connector := func(home string, args ...string) background.Current {
		return background.Current{Installed: true, Job: background.Job{
			Role: background.RoleConnector, Executable: "/bin/sh", Directory: home, Args: append([]string{"computer", "connect"}, args...),
		}}
	}
	for name, test := range map[string]struct {
		prepare func(t *testing.T, s *services, home string)
		want    string
	}{
		"work is a file": {func(t *testing.T, _ *services, home string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(home, "Work"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "not a folder"},
		"work exposes keys": {func(t *testing.T, _ *services, home string) {
			t.Helper()
			if err := os.Symlink(home, filepath.Join(home, "Work")); err != nil {
				t.Fatal(err)
			}
		}, "pairing keys"},
		"shared home": {func(_ *testing.T, s *services, home string) {
			s.current = connector(home, "--workspace", "all="+home)
		}, "pairing keys"},
		"folder is gone": {func(_ *testing.T, s *services, home string) {
			s.current = connector(home, "--workspace", "work="+home+"/gone")
		}, "not available"},
		"keys are gone": {func(_ *testing.T, s *services, home string) {
			s.current = connector(home, "--state", home+"/gone")
		}, "existing pairing"},
		"keys in use": {func(t *testing.T, s *services, home string) {
			t.Helper()
			h, dir := startHub(t), filepath.Join(home, "keys")
			if _, err := computer.Pair(t.Context(), dir, h.invite(t)); err != nil {
				t.Fatal(err)
			}
			hold(t, dir)
			s.current = connector(home, "--state", dir)
		}, "stop that command"},
		"desktop in use": {func(t *testing.T, _ *services, home string) {
			t.Helper()
			dir, err := computer.PrivateState(filepath.Join(home, ".callosum", "desktop"), true)
			if err != nil {
				t.Fatal(err)
			}
			hold(t, dir)
		}, "in a terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			s, home := newServices(t)
			test.prepare(t, s, home)
			h := startHub(t)
			_, err := Run(t.Context(), Options{Invitations: []string{h.invite(t)}, Update: s.update})
			if err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), "nothing was changed") {
				t.Fatalf("got %v, want %q", err, test.want)
			}
			if len(h.Computers()) != 0 {
				t.Error("the invitation was used")
			}
		})
	}
}

func hold(t *testing.T, dir string) {
	t.Helper()
	lock, err := computer.LockState(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
}

func TestSetupRejectsBadInput(t *testing.T) {
	s, _ := newServices(t)
	h := startHub(t)
	const stray = "secret-canary"
	for _, tokens := range [][]string{nil, {h.invite(t), stray}} {
		_, err := Run(t.Context(), Options{Invitations: tokens, Update: s.update})
		if err == nil || !strings.Contains(err.Error(), "nothing was changed") || strings.Contains(err.Error(), stray) {
			t.Errorf("got %v", err)
		}
	}
	if len(h.Computers()) != 0 {
		t.Error("a valid invitation was used beside an invalid one")
	}
}

func TestSetupExplainsLocalNetwork(t *testing.T) {
	refused := fmt.Errorf("%w: %w", computer.ErrUnreachable, &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.EHOSTUNREACH)})
	if got := explain(t.Context(), refused).Error(); !strings.Contains(got, "Local Network") || !strings.Contains(got, "not used") {
		t.Errorf("got %s", got)
	}
}
