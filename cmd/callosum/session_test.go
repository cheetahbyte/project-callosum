package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// runPiped runs the built callosum command in dir with only env set,
// stdin as input and stdout and stderr captured through pipes.
func runPiped(t *testing.T, dir string, env []string, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), sessionBinary(t), args...) //nolint:gosec // Runs the binary this package built.
	cmd.Dir, cmd.Env = dir, env
	cmd.Stdin = strings.NewReader(stdin)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), diag.String(), code
}

// saved starts a conversation with a one-shot callosum run and returns its
// conversation and run IDs.
func saved(t *testing.T, dir string, env []string, prompt string) (conversation, run string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), sessionBinary(t), "--", prompt) //nolint:gosec // Runs the binary this package built.
	cmd.Dir, cmd.Env = dir, env
	var diag bytes.Buffer
	cmd.Stderr = &diag
	if err := cmd.Run(); err != nil {
		t.Fatalf("%v: %s", err, diag.String())
	}
	_, rest, ok := strings.Cut(diag.String(), "conversation=")
	if !ok {
		t.Fatalf("no conversation in %q", diag.String())
	}
	f := strings.Fields(rest)
	return f[0], strings.TrimPrefix(f[1], "run=")
}

func TestNoArgumentsPipedPrintsUsage(t *testing.T) {
	out, diag, code := runPiped(t, t.TempDir(), []string{}, "")
	if code != 0 || !strings.HasPrefix(out, "Usage: callosum") || diag != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestToolOrLimitFlagWithoutPromptPipedIsUsageError(t *testing.T) {
	for _, args := range [][]string{{"--read-only"}, {"--max-requests", "4"}, {"--timeout", "1m"}} {
		out, diag, code := runPiped(t, t.TempDir(), []string{}, "", args...)
		if code != 2 || out != "" || !strings.HasPrefix(diag, "Usage: callosum") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, diag)
		}
	}
}

// TestInteractivePipedLimits: --max-calls given at launch bounds a piped
// session's turn, which fails before its calls run; the bounds are accepted.
func TestInteractivePipedLimits(t *testing.T) {
	// A run that ignored the limit would get its answer after the calls.
	var p *provider
	p = newProvider(t, func(n int, s *liveStream) {
		if p.afterTools(n) {
			s.answer("beyond the limit")
			return
		}
		s.calls(callBlock("ra", "read", `{"path":"a.txt"}`), callBlock("rb", "read", `{"path":"b.txt"}`))
	})
	out, diag, code := runPiped(t, t.TempDir(), p.env(t), "look\n", "--interactive", "--read-only", "--max-calls", "1", "--max-requests", "64", "--timeout", "1h")
	if code != 0 || out != "" || p.count() != 1 {
		t.Fatalf("exit %d, %d requests, stdout %q, stderr %q", code, p.count(), out, diag)
	}
	wantParts(t, diag, " · read-only · --timeout 1h0m0s --max-requests 64 --max-calls 1 · ",
		"the model asked for more than 1 tool calls in total", "failed · ")
	if strings.Contains(diag, "tool read ") {
		t.Fatalf("a call beyond the limit started:\n%s", diag)
	}
}

func TestSessionUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--interactive", "--timeout", "0"},
		{"--interactive", "--timeout", "-1s"},
		{"--interactive", "--timeout", "soon"},
		{"--interactive", "--max-requests", "0"},
		{"--interactive", "--max-requests", "65"},
		{"--interactive", "--max-calls", "0"},
		{"--interactive", "--max-calls", "257"},
		{"--interactive", "--max-calls", "many"},
		{"--interactive", "--ephemeral"},
		{"--ephemeral", "--interactive"},
		{"--interactive", "--retain-context"},
		{"--interactive", "--request-id", "r1"},
		{"--interactive", "--max-context-bytes", "10"},
		{"--interactive", "prompt"},
		{"--resume", "ID", "prompt"},
		{"--resume", "ID"}, // not a terminal and no --interactive
		{"--interactive", "--resume", " "},
		{"--interactive", "--read-only", "--allow-write"},
		{"--interactive", "--allow-native", "--read-only"},
		{"--interactive", "--bogus"},
	} {
		out, diag, code := runPiped(t, t.TempDir(), []string{}, "", args...)
		if code != 2 || out != "" || !strings.HasPrefix(diag, "Usage: callosum") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", args, code, out, diag)
		}
	}
}

func TestInteractivePipedConversation(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) { s.answer([]string{"one", "two"}[n]) })
	out, diag, code := runPiped(t, t.TempDir(), p.env(t), "first\nsecond\n", "--interactive")
	if code != 0 || out != "one\ntwo\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
	if got := p.latest(); !slices.Equal(got, []string{"first", "one", "second"}) {
		t.Fatalf("second turn sent as %q", got)
	}
	if strings.ContainsRune(out+diag, 0x1b) {
		t.Fatalf("control sequences in piped output:\nstdout %q\nstderr %q", out, diag)
	}
	if !strings.HasPrefix(diag, "callosum · ") || !strings.Contains(diag, " · no tools · ") || strings.Count(diag, "completed · ") != 2 {
		t.Fatalf("stderr %q", diag)
	}
}

func TestInteractivePipedSessionWithReadOnly(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("looked") })
	out, diag, code := runPiped(t, t.TempDir(), p.env(t), "look\n", "--interactive", "--read-only")
	if code != 0 || out != "looked\n" || !strings.Contains(diag, " · read-only · ") || strings.Count(diag, "completed · ") != 1 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestInteractiveWorkspaceSwitch(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("ok") })
	root, err := filepath.EvalSymlinks(t.TempDir()) // the session reports the real path
	if err != nil {
		t.Fatal(err)
	}
	env := p.env(t)
	a, b := filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, d := range []string{a, b} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_, diag, code := runPiped(t, a, env, "/cd ../b\n/pwd\nin b\n/cd ../nowhere\n/pwd\n", "--interactive", "--allow-write")
	if code != 0 || strings.Count(diag, "workspace "+b+" · read-only") != 3 || !strings.Contains(diag, "cannot switch the workspace") {
		t.Fatalf("exit %d, stderr %q", code, diag)
	}
	// The turn was saved to b's conversations, not a's.
	for dir, want := range map[string]int{a: 0, b: 1} {
		out, _, code := runPiped(t, dir, env, "", "resume")
		if got := strings.Count(out, "\n"); code != 0 || got != want {
			t.Errorf("%s has %d conversations, want %d: %q", dir, got, want, out)
		}
	}
}

func TestFailedRunKeepsPartialTextAndQuitExitsZero(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.text("partial") }) // ends without settling
	out, diag, code := runPiped(t, t.TempDir(), p.env(t), "fail\n", "--interactive")
	if code != 0 || out != "partial\n" || !strings.Contains(diag, "callosum: ") || !strings.Contains(diag, "failed · ") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestAllowNativeWarnsAtStart(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("unused") })
	_, diag, code := runPiped(t, t.TempDir(), p.env(t), "", "--interactive", "--allow-native")
	if code != 0 || !strings.Contains(diag, "warning: every run may execute any shell command") || p.count() != 0 {
		t.Fatalf("exit %d, stderr %q", code, diag)
	}
}

func TestInteractiveResumeShowsTranscriptAndContinues(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) { s.answer([]string{"noted", "again"}[n]) })
	dir, env := t.TempDir(), p.env(t)
	id, _ := saved(t, dir, env, "remember me")
	p.next(0)

	out, diag, code := runPiped(t, dir, env, "follow\n", "--interactive", "--resume", id)
	if code != 0 || !strings.Contains(out, "user: remember me") || !strings.HasSuffix(out, "again\n") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, diag)
	}
	if got := p.latest(); !slices.Equal(got, []string{"remember me", "noted", "follow"}) {
		t.Fatalf("follow-up sent as %q", got)
	}

	out, diag, code = runPiped(t, dir, env, "unsent\n", "--interactive", "--resume", "no-such-conversation")
	if code == 0 || p.count() != 2 {
		t.Fatalf("unknown --resume: exit %d, %d requests, stdout %q, stderr %q", code, p.count(), out, diag)
	}
}
