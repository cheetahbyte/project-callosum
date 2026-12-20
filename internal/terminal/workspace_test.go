package terminal

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// twoCheckouts makes synthetic checkouts a and b side by side, each with a
// where.txt naming it.
func twoCheckouts(t *testing.T) (a, b string) {
	t.Helper()
	root := t.TempDir()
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

func TestSwitchWaitsWhileBusyAndKeepsSteering(t *testing.T) {
	var a, b string
	e := startEditor(t, func(s *Session) {
		a, b = twoCheckouts(t)
		s.Workspace = a
	})
	run := e.working("first")
	if run.turn != (Turn{Prompt: "first", Workspace: a}) {
		t.Fatalf("first turn %+v", run.turn)
	}
	e.press("/cd ../b\r")
	e.expect("/cd waits until nothing is in flight: interrupt the run first (Ctrl-C); nothing was sent\n")
	e.expect(busyRow + "/cd ../b")
	e.press("\x15/steer be brief\r") // Ctrl-U, then steer
	e.expect(">> steering: be brief\n")
	e.press("/pwd\r")
	e.expect("workspace " + a + "\n")
	run.end(completed, nil)
	e.expect("c1 > ")
	e.press("\x1b[A\x1b[A\x1b[A\r") // Up recalls the refused /cd
	e.expect("workspace " + b + " · new conversation")
	e.expect("new > ")
	e.press("there\r")
	if next := e.sent(); next.turn != (Turn{Prompt: "there", Workspace: b}) {
		t.Fatalf("turn after the switch %+v", next.turn)
	}
	if got := e.tr.steered(); !slices.Equal(got, []steered{{a, "r1", "be brief"}}) {
		t.Fatalf("steering %+v", got)
	}
}

// TestReplacedWorkspaceIsRefused: once the workspace path names another
// directory than the one the session chose, turns and inspections there
// are refused until /cd chooses it again, which starts a new conversation.
func TestReplacedWorkspaceIsRefused(t *testing.T) {
	var a string
	e := startEditor(t, func(s *Session) {
		a, _ = twoCheckouts(t)
		s.Workspace = a
	})
	e.working("first").end(completed, nil)
	e.expect("c1 > ")
	if err := os.Rename(a, a+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(a, 0o700); err != nil {
		t.Fatal(err)
	}
	refused := "cannot use the workspace: " + a + " is no longer the directory the session chose (it was replaced, retargeted or removed); runs and inspections there are refused until /cd " + a + " chooses what it names now; nothing was sent\n"
	e.press("here\r")
	e.expect(refused)
	e.expect("c1 > here")
	e.press("\x15/resume\r")
	e.expect(refused)
	e.press("\x15/history r1\r")
	e.expect(refused)
	// A refused /resume ID is given back like every other refused line.
	e.press("\x15/resume c0\r")
	e.expect(refused)
	e.expect("c1 > /resume c0")
	e.press("\x15/pwd\r")
	e.expect("workspace " + a + " · " + a + " is no longer the directory the session chose")
	e.nothingSent()
	if got := e.tr.inspected(); len(got) != 0 {
		t.Fatalf("inspections %+v in a replaced workspace", got)
	}
	e.press("\x15/cd " + a + "\r")
	e.expect("workspace " + a + " · new conversation; the next prompt starts it\n")
	e.expect("new > ")
	e.press("here\r")
	if next := e.sent(); next.turn != (Turn{Prompt: "here", Workspace: a}) {
		t.Fatalf("turn in the chosen workspace %+v", next.turn)
	}
}

func TestReplacedWorkspaceIsRefusedWhenPiped(t *testing.T) {
	tr := &fakeTransport{t: t, sends: make(chan *fakeTurn, 1)}
	a, _ := twoCheckouts(t)
	r, w := io.Pipe()
	var out, diag strings.Builder
	s := &Session{Transport: tr, In: r, Out: &out, Err: &diag, Workspace: a}
	done := make(chan error, 1)
	go func() { done <- s.Run(t.Context()) }()
	// The session reads this line only once it has started in a.
	_, _ = io.WriteString(w, "/pwd\n")
	if err := os.Remove(filepath.Join(a, "where.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "anything there?\n")
	_ = w.Close()
	select {
	case ft := <-tr.sends:
		ft.end(Result{}, nil)
		t.Fatalf("sent %+v; the session then ended with %v", ft.turn, <-done)
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(wait):
		t.Fatal("the session did not end")
	}
	if d := diag.String(); !strings.Contains(d, "cannot use the workspace: "+a+" is no longer the directory the session chose") || !strings.Contains(d, "; nothing was sent\n") {
		t.Fatalf("diagnostics:\n%s", d)
	}
}

func TestFailedSwitchGivesThePathBack(t *testing.T) {
	var a string
	e := startEditor(t, func(s *Session) {
		a, _ = twoCheckouts(t)
		s.Workspace = a
	})
	e.press("/cd nowhere\r")
	e.expect("cannot switch the workspace: ")
	e.expect("; still in " + a + "; nothing was sent\n")
	e.expect("new > /cd nowhere")
	e.press("\x15/resume\r")
	e.expect(">> command: /resume")
	e.press("\x15x\r")
	if ft := e.sent(); ft.turn.Workspace != a {
		t.Fatalf("turn ran in %q", ft.turn.Workspace)
	}
	if dirs := e.tr.inDirs; len(dirs) != 1 || dirs[0] != a {
		t.Fatalf("inspection workspaces %q", dirs)
	}
}

func TestSessionRefusesUnusableStartingWorkspace(t *testing.T) {
	var out, diag strings.Builder
	s := &Session{Transport: &fakeTransport{t: t}, In: strings.NewReader("x\n"), Out: &out, Err: &diag, Workspace: filepath.Join(t.TempDir(), "gone")}
	if err := s.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "no such directory") {
		t.Fatalf("error %v", err)
	}
}
