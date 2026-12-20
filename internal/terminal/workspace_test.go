package terminal

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// cwd is the test's working directory.
func cwd(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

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

func toolNames(r wire.Request) []string {
	var names []string
	for _, tool := range r.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

// lastToolResult is the text of the last message of request n, which
// carries the tool result of the turn's read.
func lastToolResult(p *provider, n int) string {
	texts := p.texts(n)
	return texts[len(texts)-1]
}

func TestSwitchedWorkspaceRunsLaterTurnsThere(t *testing.T) {
	// Every turn reads where.txt, then answers.
	p := newProvider(t, func(n int, s *stream) {
		if n%2 == 0 {
			s.line(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":"w","name":"read","args":{"path":"where.txt"}}],"stopReason":"tool_calls"}}`)
			return
		}
		s.answer("read it")
	})
	p.setenv(t)
	launched := cwd(t)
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
	s := &Session{Transport: &CLI{Path: callosumBin}, In: strings.NewReader(script), Out: &out, Err: &diag, Workspace: a, Access: AccessWrite}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	d := diag.String()
	reqs := p.requests()
	if len(reqs) != 8 {
		t.Fatalf("%d requests; diagnostics:\n%s", len(reqs), d)
	}
	readTools := []string{"delegate", "delegation_result", "find", "grep", "list", "read"}
	writeTools := []string{"delegate", "delegation_result", "edit", "find", "grep", "list", "read", "write"}
	for _, c := range []struct {
		n     int
		where string
		tools []string
	}{
		{1, "checkout-a", writeTools},
		{3, "checkout-b", readTools},
		{5, "checkout-b", readTools}, // invalid paths kept b
		{7, "checkout-a", writeTools},
	} {
		if got := lastToolResult(p, c.n); !strings.Contains(got, c.where) {
			t.Errorf("request %d read %q, want %s", c.n, got, c.where)
		}
		if got := toolNames(reqs[c.n]); !slices.Equal(got, c.tools) {
			t.Errorf("request %d offered %q, want %q", c.n, got, c.tools)
		}
	}
	// A switch starts a new conversation; a failed one continues it.
	if got := p.texts(2); !slices.Equal(got, []string{"where?"}) {
		t.Errorf("first turn in b sent as %q", got)
	}
	if got := p.texts(4); len(got) != 3 || got[0] != "where?" || got[2] != "follow-up" {
		t.Errorf("follow-up after failed switches sent as %q", got)
	}
	if got := p.texts(6); !slices.Equal(got, []string{"where again?"}) {
		t.Errorf("first turn back in a sent as %q", got)
	}
	for _, want := range []string{
		"workspace " + a + " · allow-write\n",
		"workspace " + b + " · read-only · new conversation; the next prompt starts it\n",
		"runs here are read-only: allow-write was granted for " + a + "; switching back restores it\n",
		"workspace " + b + " · read-only (allow-write applies only in " + a + ")\n",
		"cannot switch the workspace: " + filepath.Join(b, "missing") + ": no such directory",
		"; still in " + b + "; nothing was sent\n",
		filepath.Join(b, "~") + ": no such directory (the path is taken literally",
		filepath.Join(b, "$B") + ": no such directory (the path is taken literally",
		filepath.Join(a, "where.txt") + " is not a directory",
		"back where the session started: runs have allow-write again\n",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("diagnostics lack %q:\n%s", want, d)
		}
	}
	// /resume listed the conversations of b only: the one started there.
	if listed := strings.Count(out.String(), "\t"); listed != 2 {
		t.Errorf("/resume in b listed %d fields, want one conversation:\n%s", listed, out.String())
	}
	if cwd(t) != launched {
		t.Error("the session changed the process's working directory")
	}
	if entries, _ := os.ReadDir(launched); len(entries) != 0 {
		t.Errorf("turns ran in the launch directory: %v", entries)
	}
}

func TestSwitchWaitsWhileBusyAndKeepsSteering(t *testing.T) {
	var a, b string
	e := startEditor(t, func(s *Session) {
		a, b = twoCheckouts(t)
		s.Workspace, s.Access = a, AccessNative
	})
	if !strings.Contains(e.screen.String(), "warning: every run may execute any shell command") {
		t.Fatal("no native warning at start")
	}
	run := e.working("first")
	if run.turn.Workspace != a || run.turn.Access != AccessNative {
		t.Fatalf("first turn %+v", run.turn)
	}
	e.press("/cd ../b\r")
	e.expect("/cd waits until nothing is in flight: interrupt the run first (Ctrl-C); nothing was sent\n")
	e.expect(busyRow + "/cd ../b")
	e.press("\x15/steer be brief\r") // Ctrl-U, then steer
	e.expect(">> steering: be brief\n")
	e.press("/pwd\r")
	e.expect("workspace " + a + " · allow-native\n")
	run.end(completed, nil)
	e.expect("(allow-native) c1 > ")
	e.press("\x1b[A\x1b[A\x1b[A\r") // Up recalls the refused /cd
	e.expect("workspace " + b + " · read-only · new conversation")
	e.expect("(read-only) new > ")
	e.press("there\r")
	if next := e.sent(); next.turn != (Turn{Prompt: "there", Access: AccessReadOnly, Workspace: b}) {
		t.Fatalf("turn after the switch %+v", next.turn)
	}
	if got := e.tr.inspected(); len(got) != 1 || got[0][0] != "steer" || e.tr.inDirs[0] != a {
		t.Fatalf("inspections %q in %q", got, e.tr.inDirs)
	}
}

func TestReturnToReplacedStartingWorkspaceStaysReadOnly(t *testing.T) {
	var a string
	e := startEditor(t, func(s *Session) {
		a, _ = twoCheckouts(t)
		s.Workspace, s.Access = a, AccessWrite
	})
	e.press("/cd ../b\r")
	e.expect("(read-only) new > ")
	if err := os.Rename(a, a+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(a, 0o700); err != nil {
		t.Fatal(err)
	}
	e.press("/cd " + a + "\r")
	e.expect("runs here are read-only: " + a + " no longer names the directory the session started in, and allow-write was granted for that directory only\n")
	e.press("/pwd\r")
	e.expect("workspace " + a + " · read-only (allow-write applies only to the directory the session started in, and " + a + " no longer names it)\n")
	e.press("here\r")
	if next := e.sent(); next.turn != (Turn{Prompt: "here", Access: AccessReadOnly, Workspace: a}) {
		t.Fatalf("turn in the replaced workspace %+v", next.turn)
	}
	if strings.Contains(e.screen.String(), "back where the session started") {
		t.Fatal("claimed the grant was restored")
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
	e.expect("(read-only) new > /cd nowhere")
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
	s := &Session{Transport: &CLI{Path: callosumBin}, In: strings.NewReader("x\n"), Out: &out, Err: &diag, Workspace: filepath.Join(t.TempDir(), "gone")}
	if err := s.Run(t.Context()); err == nil || !strings.Contains(err.Error(), "no such directory") {
		t.Fatalf("error %v", err)
	}
}
