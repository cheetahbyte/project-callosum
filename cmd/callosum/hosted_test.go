//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The host and every client below run as separate processes of the
// re-executed test binary (see TestMain), against one loopback Soma. Steps
// wait for lines the processes print and for model requests to arrive,
// never for time to pass.

// shortHome returns a private data directory short enough for the
// default socket path under it.
func shortHome(t *testing.T) string {
	t.Helper()
	// t.TempDir paths on macOS can exceed the 103-byte sun_path limit.
	dir, err := os.MkdirTemp("/tmp", "callosum-") //nolint:usetesting // t.TempDir is too long for sun_path on macOS, see above
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// hostEnv is the environment of a host or client process: p as Soma and
// home as CALLOSUM_HOME.
func hostEnv(p *provider, home string) []string {
	return []string{"SOMA_URL=" + p.srv.URL, "SOMA_TOKEN=fixture-token", "SOMA_UPSTREAM=fixture", "SOMA_MODEL=test-model", "CALLOSUM_HOME=" + home}
}

// served starts `host serve` in dir and returns it with its serving line.
func served(t *testing.T, dir string, env []string) (*child, string) {
	t.Helper()
	h := spawn(t, dir, env, "host", "serve")
	return h, h.await(t, "host serving ")
}

// stopHost stops a host with SIGTERM, requires a clean exit and returns
// its stderr.
func stopHost(t *testing.T, h *child) string {
	t.Helper()
	if err := h.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := h.wait(t)
	if code != 0 || !strings.Contains(stderr, "host stopped instance=") {
		t.Fatalf("host exited %d:\n%s", code, stderr)
	}
	return stderr
}

func wantNoSecrets(t *testing.T, p *provider, texts ...string) {
	t.Helper()
	for _, s := range texts {
		for _, secret := range []string{"fixture-token", p.srv.URL, strings.TrimPrefix(p.srv.URL, "http://")} {
			if strings.Contains(s, secret) {
				t.Errorf("output leaked %q:\n%s", secret, s)
			}
		}
	}
}

func TestHostStartChoosesTargetAndEffort(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("answer") })
	ws, env := t.TempDir(), hostEnv(p, shortHome(t))
	host, _ := served(t, ws, env)
	defer stopHost(t, host)
	out, diag, code := runChild(t, ws, env, "host", "start", "--upstream", "alternate", "--model", "other-model", "--effort", "high", "hello")
	if code != 0 || out != "answer" {
		t.Fatalf("host start: %d %q %q", code, out, diag)
	}
	p.next(0)
	p.mu.Lock()
	got := p.reqs[0]
	p.mu.Unlock()
	if got.Model != "other-model" || got.Thinking != "high" {
		t.Fatalf("unexpected target: %q, thinking %q", got.Model, got.Thinking)
	}
	out, diag, code = runChild(t, ws, env, "read", "run", field(t, diag, "run="))
	if code != 0 || !strings.Contains(out, `"upstream":"alternate"`) {
		t.Fatalf("saved target: %d %q %q", code, out, diag)
	}
}

func TestHostedRunSurvivesClientsAndHostRestart(t *testing.T) {
	const (
		prompt = "hosted-prompt-sentinel: write the note"
		reply  = "The note is written."
	)
	gate := make(chan struct{})
	p := newProvider(t, func(n int, s *liveStream) {
		switch n {
		case 0:
			select {
			case <-gate:
			case <-s.r.Context().Done():
				return
			}
			s.line(`{"done":true,"message":` + calls("", callBlock("w1", "write", `{"path":"note.txt","content":"hosted note\n"}`)) + `}`)
		case 1:
			s.answer(reply)
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	home, ws := shortHome(t), t.TempDir()
	canonical, err := filepath.EvalSymlinks(ws)
	if err != nil {
		t.Fatal(err)
	}
	env := hostEnv(p, home)

	// 1. An explicit host; one client starts the run and leaves, another
	// follows it to the end.
	host, serving := served(t, ws, env)
	sock, instance := field(t, serving, "socket="), field(t, serving, "instance=")
	wantParts(t, serving, "workspace="+canonical, "pid=")
	if filepath.Dir(sock) != filepath.Join(home, "host") || !strings.HasSuffix(sock, ".sock") {
		t.Errorf("default socket = %s, want one in %s/host", sock, home)
	}
	_, startErr, code := runChild(t, ws, env, "host", "start", "--detach", "--request-id", "req-1", prompt)
	if code != 0 {
		t.Fatalf("start exited %d:\n%s", code, startErr)
	}
	runID := field(t, startErr, "run=")
	wantParts(t, startErr, "request=req-1", "duplicate=false", "callosum host attach "+runID)
	p.next(0)

	attach := spawn(t, ws, env, "host", "attach", runID)
	attach.await(t, "snapshot run="+runID)
	close(gate)
	out, attachErr, code := attach.wait(t)
	if code != 0 || out != reply {
		t.Fatalf("attach exited %d with %q:\n%s", code, out, attachErr)
	}
	wantParts(t, attachErr, "tool=write phase=started", "tool=write phase=finished outcome=", `changed="note.txt"`,
		"run="+runID+" outcome=completed", "requests=2 calls=1")
	if b, err := os.ReadFile(filepath.Join(ws, "note.txt")); err != nil || string(b) != "hosted note\n" { //nolint:gosec // The test's own workspace.
		t.Errorf("note = %q, %v", b, err)
	}

	_, status, code := runChild(t, ws, env, "host", "status")
	if code != 0 {
		t.Fatalf("status exited %d:\n%s", code, status)
	}
	wantParts(t, status, "socket="+sock, "workspace="+canonical, "instance="+instance, "durable=true")
	if field(t, status, "pid=") != field(t, serving, "pid=") {
		t.Errorf("status names another process:\n%s", status)
	}
	_, runStatus, code := runChild(t, ws, env, "host", "status", runID)
	if code != 0 || !strings.Contains(runStatus, "status=ended") || !strings.Contains(runStatus, "outcome=completed") {
		t.Errorf("status %s exited %d:\n%s", runID, code, runStatus)
	}

	// 2. Without a host, clients say so and start nothing.
	first := stopHost(t, host)
	if _, err := os.Stat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("socket after stop: %v", err)
	}
	for _, args := range [][]string{{"status"}, {"attach", runID}, {"start", "--request-id", "req-1", prompt}, {"cancel", runID}} {
		_, stderr, status := runChild(t, ws, env, append([]string{"host"}, args...)...)
		if status != 1 || !strings.Contains(stderr, "no host is serving "+sock) || !strings.Contains(stderr, "callosum host serve") {
			t.Errorf("%v without a host exited %d:\n%s", args, status, stderr)
		}
	}

	// 3. A new host reports the run from the work history and dedupes the
	// request ID; nothing reaches the model.
	host2, serving2 := served(t, ws, env)
	if field(t, serving2, "instance=") == instance || field(t, serving2, "socket=") != sock {
		t.Errorf("restarted host = %q, want a new instance on %s", serving2, sock)
	}
	out, saved, code := runChild(t, ws, env, "host", "attach", runID)
	if code != 0 || out != reply {
		t.Fatalf("attach after restart exited %d with %q:\n%s", code, out, saved)
	}
	wantParts(t, saved, "saved=true", "events are not replayed", "run="+runID+" outcome=completed")
	if strings.Contains(saved, "tool=") {
		t.Errorf("attach after restart replayed events:\n%s", saved)
	}
	_, dup, code := runChild(t, ws, env, "host", "start", "--detach", "--request-id", "req-1", prompt)
	if code != 0 {
		t.Fatalf("resend exited %d:\n%s", code, dup)
	}
	wantParts(t, dup, "run="+runID, "duplicate=true", "outcome=completed")
	_, conflict, code := runChild(t, ws, env, "host", "start", "--detach", "--request-id", "req-1", "another prompt")
	if code != 1 || !strings.Contains(conflict, "request ID req-1 was already used with different run input") {
		t.Errorf("conflicting resend exited %d:\n%s", code, conflict)
	}
	if n := p.count(); n != 2 {
		t.Errorf("Soma saw %d model requests, want 2", n)
	}
	stopped := stopHost(t, host2)
	wantNoSecrets(t, p, first, stopped, startErr, attachErr, status, runStatus, saved, dup, conflict)
	for _, s := range []string{first, stopped, attachErr, status, runStatus, saved, dup, conflict} {
		if strings.Contains(s, prompt) {
			t.Errorf("output shows the prompt:\n%s", s)
		}
	}
}

func TestHostedCancelAndLeavingClients(t *testing.T) {
	const prompt = "hosted-prompt-sentinel: wait"
	p := newProvider(t, func(n int, s *liveStream) {
		if n != 0 {
			t.Errorf("unexpected model request %d", n)
			return
		}
		s.block()
	})
	home, ws := shortHome(t), t.TempDir()
	env := hostEnv(p, home)
	host, serving := served(t, ws, env)
	sock := field(t, serving, "socket=")

	_, second, code := runChild(t, ws, env, "host", "serve")
	if code != 1 || !strings.Contains(second, "another host is already serving") {
		t.Errorf("second host exited %d:\n%s", code, second)
	}

	// A following starter that is interrupted leaves the run alive.
	follower := spawn(t, ws, env, "host", "start", "--request-id", "req-c", prompt)
	runID := field(t, follower.await(t, "run="), "run=")
	follower.await(t, "snapshot run="+runID)
	p.next(0)
	if err := follower.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := follower.wait(t); code != 130 || !strings.Contains(stderr, "continues on the host") {
		t.Fatalf("interrupted follower exited %d:\n%s", code, stderr)
	}
	if _, stderr, code := runChild(t, ws, env, "host", "status", runID); code != 0 || !strings.Contains(stderr, "status=active") {
		t.Fatalf("run after its follower left exited %d:\n%s", code, stderr)
	}

	// Another directory is refused by the host, and has no host of its own.
	other := t.TempDir()
	if _, stderr, code := runChild(t, other, env, "host", "start", "--socket", sock, prompt); code != 1 || !strings.Contains(stderr, "serves another workspace") {
		t.Errorf("start from another directory exited %d:\n%s", code, stderr)
	}
	if _, stderr, code := runChild(t, other, env, "host", "status"); code != 1 || !strings.Contains(stderr, "no host is serving") {
		t.Errorf("status from another directory exited %d:\n%s", code, stderr)
	}

	// A second client cancels; a third sees the outcome.
	if _, stderr, code := runChild(t, ws, env, "host", "cancel", runID); code != 0 || !strings.Contains(stderr, "run="+runID+" status=") {
		t.Fatalf("cancel exited %d:\n%s", code, stderr)
	}
	if out, stderr, code := runChild(t, ws, env, "host", "attach", runID); code != 130 || out != "" || !strings.Contains(stderr, "run="+runID+" outcome=cancelled") {
		t.Errorf("attach after cancel exited %d with %q:\n%s", code, out, stderr)
	}
	if _, stderr, code := runChild(t, ws, env, "host", "attach", "no-such-run"); code != 1 || !strings.Contains(stderr, "knows no run no-such-run") {
		t.Errorf("attach to an unknown run exited %d:\n%s", code, stderr)
	}
	if n := p.count(); n != 1 {
		t.Errorf("Soma saw %d model requests, want 1", n)
	}
	stopHost(t, host)
}

func TestHostedUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"host"}, {"host", "bogus"}, {"host", "serve", "private"}, {"host", "start"}, {"host", "start", " "},
		{"host", "start", "a", "private"}, {"host", "start", "--timeout", "0", "private"},
		{"host", "start", "--request-id", " ", "private"}, {"host", "start", "--after", "1", "private"},
		{"host", "attach"}, {"host", "attach", "--after", "-1", "run"}, {"host", "attach", "--detach", "run"},
		{"host", "status", "a", "b"}, {"host", "cancel"}, {"host", "cancel", "--socket", "", "run"},
	} {
		var out, stderr bytes.Buffer
		code := run(args, &out, &stderr)
		if code != 2 || out.Len() != 0 || !strings.HasPrefix(stderr.String(), "Usage: callosum") || strings.Contains(stderr.String(), "private") {
			t.Errorf("%q: status %d, output %q, stderr %.80q", args, code, out.String(), stderr.String())
		}
	}
}
