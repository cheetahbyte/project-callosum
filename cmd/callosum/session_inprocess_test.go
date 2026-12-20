package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// These tests run a whole session in the test process: scripted line
// input, the session's transport and the runtime, against a loopback
// provider.

func TestScriptedSessionInput(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) { s.answer([]string{"one", "two", "three"}[n]) })
	tr, dir := transportFor(t, p)
	script := "first \\\nline two\n\n   \n/bogus\nfollow-up\n/new\nfresh"
	var out, diag strings.Builder
	s := &terminal.Session{Transport: tr, In: strings.NewReader(script), Out: &out, Err: &diag, Workspace: dir}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := p.count(); n != 3 {
		t.Fatalf("%d requests; diagnostics:\n%s", n, diag.String())
	}
	if got := p.texts(0); !slices.Equal(got, []string{"first \nline two"}) {
		t.Errorf("continued prompt sent as %q", got)
	}
	if got := p.texts(1); !slices.Equal(got, []string{"first \nline two", "one", "follow-up"}) {
		t.Errorf("follow-up sent as %q", got)
	}
	if got := p.texts(2); !slices.Equal(got, []string{"fresh"}) {
		t.Errorf("/new did not start a new conversation: %q", got)
	}
	if out.String() != "one\ntwo\nthree\n" {
		t.Errorf("answers %q", out.String())
	}
	d := diag.String()
	if !strings.HasPrefix(d, "callosum · ") || !strings.Contains(d, " · /help lists commands\n") || !strings.Contains(d, "unknown command /bogus") ||
		strings.Count(d, "completed · ") != 3 || strings.ContainsRune(d+out.String(), 0x1b) {
		t.Errorf("diagnostics:\n%s", d)
	}
	// Each turn leaves its summary and nothing else: no line of the
	// one-shot command's progress vocabulary.
	for _, gone := range []string{"conversation=", "run=", "state=", "follows="} {
		if strings.Contains(d, gone) {
			t.Errorf("diagnostics show %q:\n%s", gone, d)
		}
	}
}

func TestFailedInspectionIsReportedOnce(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("unused") })
	tr, dir := transportFor(t, p)
	var out, diag strings.Builder
	s := &terminal.Session{Transport: tr, In: strings.NewReader("/resume no-such-conversation\n/history no-such-run\nx\n"), Out: &out, Err: &diag, Workspace: dir}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	// The failed /resume did not become the conversation of the next turn.
	if d := diag.String(); strings.Count(d, "\ncallosum: ") != 2 || strings.Contains(d, "continuing conversation") || p.count() != 1 || !slices.Equal(p.texts(0), []string{"x"}) {
		t.Fatalf("stdout %q, diagnostics:\n%s", out.String(), d)
	}
}

// twoCheckouts makes synthetic checkouts a and b side by side, each with a
// where.txt naming it.
func twoCheckouts(t *testing.T) (a, b string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, b = filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, d := range []string{a, b} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "where.txt"), []byte("checkout-"+filepath.Base(d)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}

// conversations counts the saved conversations of workspace dir.
func conversations(t *testing.T, tr *inProcess, dir string) int {
	t.Helper()
	var out, diag strings.Builder
	if err := tr.Inspect(t.Context(), dir, terminal.Inspection{}, &out, &diag); err != nil {
		t.Fatalf("%v: %s", err, diag.String())
	}
	return strings.Count(out.String(), "\n")
}

func TestSwitchedWorkspaceRunsLaterTurnsThere(t *testing.T) {
	p := newProvider(t, func(_ int, s *liveStream) { s.answer("ok") })
	tr, _ := transportFor(t, p)
	launched := t.TempDir()
	t.Chdir(launched)
	a, b := twoCheckouts(t)
	t.Setenv("HOME", b)
	t.Setenv("B", b)
	script := strings.Join([]string{
		"where?", "/pwd",
		"/cd ../b", "/pwd",
		"where?",
		"/cd missing", "/cd ~", "/workspace $B", "/cd ../a/where.txt",
		"follow-up",
		"/resume",
		"/workspace " + a,
		"where again?",
	}, "\n") + "\n"
	var out, diag strings.Builder
	s := &terminal.Session{Transport: tr, In: strings.NewReader(script), Out: &out, Err: &diag, Workspace: a}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	d := diag.String()
	if p.count() != 4 {
		t.Fatalf("%d requests; diagnostics:\n%s", p.count(), d)
	}
	// Ordinary turns keep the runtime coding tools after a switch.
	p.mu.Lock()
	for i, r := range p.reqs {
		if len(r.Tools) == 0 {
			t.Errorf("request %d offered %d tools", i, len(r.Tools))
		}
	}
	p.mu.Unlock()
	// A switch starts a new conversation; a failed one continues it.
	if got := p.texts(1); !slices.Equal(got, []string{"where?"}) {
		t.Errorf("first turn in b sent as %q", got)
	}
	if got := p.texts(2); len(got) != 3 || got[0] != "where?" || got[2] != "follow-up" {
		t.Errorf("follow-up after failed switches sent as %q", got)
	}
	if got := p.texts(3); !slices.Equal(got, []string{"where again?"}) {
		t.Errorf("first turn back in a sent as %q", got)
	}
	for _, want := range []string{
		"workspace " + a + "\n",
		"workspace " + b + " · new conversation; the next prompt starts it\n",
		"workspace " + b + "\n",
		"cannot switch the workspace: " + filepath.Join(b, "missing") + ": no such directory",
		"; still in " + b + "; nothing was sent\n",
		filepath.Join(b, "~") + ": no such directory (the path is taken literally",
		filepath.Join(b, "$B") + ": no such directory (the path is taken literally",
		filepath.Join(a, "where.txt") + " is not a directory",
		"workspace " + a + " · new conversation; the next prompt starts it\n",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("diagnostics lack %q:\n%s", want, d)
		}
	}
	for _, gone := range []string{"read-only", "allow-", "warning", "no tools"} {
		if strings.Contains(d, gone) {
			t.Errorf("diagnostics mention %q:\n%s", gone, d)
		}
	}
	// /resume listed the conversations of b only: the one started there.
	if listed := strings.Count(out.String(), "\t"); listed != 2 {
		t.Errorf("/resume in b listed %d fields, want one conversation:\n%s", listed, out.String())
	}
	// Each turn was saved in the workspace it ran in.
	if na, nb := conversations(t, tr, a), conversations(t, tr, b); na != 2 || nb != 1 {
		t.Errorf("a has %d conversations and b %d, want 2 and 1", na, nb)
	}
	if cwd, err := os.Getwd(); err != nil || filepath.Base(cwd) != filepath.Base(launched) {
		t.Errorf("the session changed the process's working directory to %s, %v", cwd, err)
	}
	if entries, _ := os.ReadDir(launched); len(entries) != 0 {
		t.Errorf("turns ran in the launch directory: %v", entries)
	}
}

// /context measures the session's conversation without sending anything,
// and /handoff PROMPT starts a new conversation from a handoff record of
// it, which later prompts continue. Both need a conversation first.
func TestSessionContextAndHandoff(t *testing.T) {
	p := newProvider(t, func(n int, s *liveStream) { s.answer([]string{"one", "two", "three"}[n]) })
	tr, dir := transportFor(t, p)
	script := "/context\n/handoff too early\nfirst\n/context\n/handoff carry on\nafter\n"
	var out, diag strings.Builder
	s := &terminal.Session{Transport: tr, In: strings.NewReader(script), Out: &out, Err: &diag, Workspace: dir}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	d := diag.String()
	if n := p.count(); n != 3 {
		t.Fatalf("%d requests; diagnostics:\n%s", n, d)
	}
	if strings.Count(d, "no conversation yet") != 2 {
		t.Errorf("commands before a conversation were not refused:\n%s", d)
	}
	o := out.String()
	if !strings.Contains(o, "context_bytes=") || !strings.Contains(o, " masked=0 masked_bytes=0\n") ||
		!strings.Contains(o, "turn=1 outcome=completed bytes=") {
		t.Errorf("/context printed:\n%s", o)
	}
	handoff := p.texts(1)
	// The record and the prompt are one user message.
	if len(handoff) != 1 || !strings.HasPrefix(handoff[0], "[Callosum handoff record of conversation ") ||
		!strings.Contains(handoff[0], "user: first\n") || !strings.HasSuffix(handoff[0], "carry on") {
		t.Errorf("handoff sent %q", handoff)
	}
	if got := p.texts(2); len(got) != 3 || got[0] != handoff[0] || got[1] != "two" || got[2] != "after" {
		t.Errorf("the prompt after the handoff sent %q", got)
	}
	if n := conversations(t, tr, dir); n != 2 {
		t.Errorf("%d conversations, want the first and its handoff", n)
	}
}
