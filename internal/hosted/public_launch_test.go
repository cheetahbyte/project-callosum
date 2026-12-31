//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// commandBinary builds the callosum command.
func commandBinary(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "callosum")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", exe, "../../cmd/callosum") //nolint:gosec // G204: this repository's command and a test-owned output.
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build callosum: %v\n%s", err, out)
	}
	return exe
}

// stopLaunched ends the host serving opts, if any, and waits until it is gone.
func stopLaunched(t *testing.T, opts callosum.Options) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testLimit)
	defer cancel()
	c, err := callosum.Open(ctx, opts)
	if err != nil {
		return
	}
	defer c.Close()
	_ = syscall.Kill(c.Host().PID, syscall.SIGTERM) // gone is what the loop checks
	for ctx.Err() == nil {
		if _, err = c.Ping(ctx); errors.Is(err, callosum.ErrUnavailable) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the launched host did not stop")
}

func TestPublicClientLaunchesOneHostThatOutlivesItsLaunchers(t *testing.T) {
	exe := commandBinary(t)
	ctx := testCtx(t)
	e := newPublicEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Launched.")
	})
	opts := callosum.Options{Workspace: e.workspace, DataDir: e.dataDir}
	launch := callosum.LaunchOptions{Options: opts, Executable: exe, Env: []string{
		"SOMA_URL=" + e.f.srv.URL, "SOMA_TOKEN=" + somaToken, "SOMA_UPSTREAM=scripted", "SOMA_MODEL=test-model",
	}}
	t.Cleanup(func() { stopLaunched(t, opts) })

	if _, err := callosum.Open(ctx, opts); !errors.Is(err, callosum.ErrUnavailable) {
		t.Fatalf("Open = %v, want it to start nothing", err)
	}
	type result struct {
		c       *callosum.Client
		started bool
		err     error
	}
	const launchers = 3
	results := make(chan result, launchers)
	for range launchers {
		go func() {
			c, started, err := callosum.OpenOrStart(ctx, launch)
			results <- result{c, started, err}
		}()
	}
	started, instance := 0, ""
	for range launchers {
		r := receive(ctx, t, results)
		if r.err != nil {
			t.Fatalf("OpenOrStart: %v", r.err)
		}
		if r.started {
			started++
		}
		if instance == "" {
			instance = r.c.Host().InstanceID
		}
		if r.c.Host().InstanceID != instance || r.c.Host().Workspace != e.workspace {
			t.Errorf("host = %s, want instance %s", dump(r.c.Host()), instance)
		}
		r.c.Close()
	}
	if started != 1 {
		t.Errorf("%d launchers report starting the host, want 1", started)
	}

	c, again, err := callosum.OpenOrStart(ctx, launch)
	if err != nil || again || c.Host().InstanceID != instance {
		t.Fatalf("second launch started %v, %v; want the same host reused", again, err)
	}
	defer c.Close()
	if group, groupErr := syscall.Getpgid(c.Host().PID); groupErr != nil || group != c.Host().PID {
		t.Errorf("the host is in process group %d, %v; want its own, so Ctrl-C in the launcher's terminal spares it", group, groupErr)
	}
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-launched", Prompt: "hello"})
	var s screen
	if err = s.follow(ctx, c, run.Run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	wantScreen(t, &s, run.Run.RunID, "Launched.", "completed")
}

func TestPublicClientReportsWhyALaunchFailed(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	dir := t.TempDir()
	failing := filepath.Join(dir, "failing")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\necho \"cannot serve: $1 $2 token=$SECRET_TOKEN\" >&2\nexit 1\n"), 0o700); err != nil { //nolint:gosec // G306: the test runs this script.
		t.Fatal(err)
	}
	t.Setenv("SECRET_TOKEN", "leaked")
	launch := callosum.LaunchOptions{Options: callosum.Options{Workspace: e.workspace, DataDir: e.dataDir}, Executable: failing}
	_, started, err := callosum.OpenOrStart(ctx, launch)
	if started || !errors.Is(err, callosum.ErrUnavailable) || !strings.Contains(err.Error(), "cannot serve: host serve token=") {
		t.Errorf("failed launch = %v, %v; want ErrUnavailable with the host's message", started, err)
	}
	if err != nil && strings.Contains(err.Error(), "leaked") {
		t.Errorf("the host inherited a variable nobody passed: %v", err)
	}

	for name, exe := range map[string]string{"relative": "callosum", "empty": "", "missing": filepath.Join(dir, "missing")} {
		launch.Executable = exe
		if _, _, err = callosum.OpenOrStart(ctx, launch); err == nil {
			t.Errorf("%s executable was accepted", name)
		}
	}

	hanging := filepath.Join(dir, "hanging")
	if err = os.WriteFile(hanging, []byte("#!/bin/sh\nexec sleep 3\n"), 0o700); err != nil { //nolint:gosec // G306: the test runs this script.
		t.Fatal(err)
	}
	launch.Executable = hanging
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, _, err = callosum.OpenOrStart(short, launch); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "process") {
		t.Errorf("silent launch = %v, want the deadline and the process left behind", err)
	}
}

func TestPublicClientLaunchesNothingBesideAnAnsweringHost(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	serveHost(t, e.path, hostedInMemory())
	marker := filepath.Join(t.TempDir(), "ran")
	exe := filepath.Join(t.TempDir(), "touch")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o700); err != nil { //nolint:gosec // G306: the test runs this script.
		t.Fatal(err)
	}
	_, _, err := callosum.OpenOrStart(ctx, callosum.LaunchOptions{Options: callosum.Options{Workspace: e.workspace, DataDir: e.dataDir}, Executable: exe})
	if !errors.Is(err, callosum.ErrWrongHost) {
		t.Errorf("OpenOrStart beside a foreign host = %v, want ErrWrongHost", err)
	}
	if _, err = os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a host was launched although one answers: %v", err)
	}
}

func hostedInMemory() hosted.Options { return hosted.Options{Run: newIdleRun} }

func newIdleRun(ctx context.Context, _ string, _ inference.Observer) (inference.Result, error) {
	return inference.Result{}, ctx.Err()
}

func TestPublicClientWaitsForLosingLauncher(t *testing.T) {
	exe := commandBinary(t)
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	opts := callosum.Options{Workspace: e.workspace, DataDir: e.dataDir}
	t.Cleanup(func() { stopLaunched(t, opts) })
	slow := filepath.Join(t.TempDir(), "slow")
	if err := os.WriteFile(slow, []byte("#!/bin/sh\ntouch ready\ni=0; while [ ! -f release ]; do i=$((i+1)); [ $i -lt 1000 ] || exit 1; sleep 0.02; done\nsleep 0.3\ntouch done\n"), 0o700); err != nil { //nolint:gosec // The fixture is a test-owned executable.
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		c, _, err := callosum.OpenOrStart(ctx, callosum.LaunchOptions{Options: opts, Executable: slow})
		if c != nil {
			c.Close()
		}
		result <- err
	}()
	release := func() {
		if err := os.WriteFile(filepath.Join(e.workspace, "release"), nil, 0o600); err != nil {
			t.Error(err)
		}
	}
	defer release()
	for {
		if _, err := os.Stat(filepath.Join(e.workspace, "ready")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	c, _, err := callosum.OpenOrStart(ctx, callosum.LaunchOptions{Options: opts, Executable: exe})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	release()
	if err := receive(ctx, t, result); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.workspace, "done")); err != nil {
		t.Fatal("OpenOrStart returned while its losing child could still claim the socket")
	}
}
