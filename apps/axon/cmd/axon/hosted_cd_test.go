package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

type directorySession struct {
	coreSession
	paths chan string
}

func (s *directorySession) Directory(path string) (string, error) {
	s.paths <- path
	return path, nil
}

func TestCDSendsTheWholePathToTheSession(t *testing.T) {
	for text, want := range map[string]string{
		"/cd /tmp/axon":                  "/tmp/axon",
		"/cd   /tmp/axon":                "/tmp/axon",
		"/cd \t ../axon":                 "../axon",
		"/cd  ~/My Projects/axon  ":      "~/My Projects/axon",
		"/cd /Users/me/My Projects/axon": "/Users/me/My Projects/axon",
	} {
		a, _ := coreUI()
		s := &directorySession{paths: make(chan string, 1)}
		a.client = s
		a.submit(text, modeSend)
		if got := <-s.paths; got != want || a.task != "" || a.switchTo == nil || a.switchTo.dir != want {
			t.Errorf("%q changed to %q (task %q, switch %+v), want %q", text, got, a.task, a.switchTo, want)
		}
	}
}

func realDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCallosumDirectoryResolvesAgainstTheWorkspace(t *testing.T) {
	h, s := startCallosumSession(t)
	home := realDir(t)
	t.Setenv("HOME", home)
	for _, dir := range []string{filepath.Join(h.workspace, "My Projects"), filepath.Join(home, "code")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeHostedFile(t, h.workspace, "file")
	if err := os.Symlink(home, filepath.Join(h.workspace, "link")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"My Projects": filepath.Join(h.workspace, "My Projects"),
		"..":          filepath.Dir(h.workspace),
		".":           h.workspace,
		"link":        home,
		"~":           home,
		"~/code":      filepath.Join(home, "code"),
		home:          home,
	} {
		if got, err := s.Directory(path); err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", path, got, err, want)
		}
	}
	for _, path := range []string{"missing", "file"} {
		if got, err := s.Directory(path); err == nil {
			t.Errorf("%q = %q, want an error", path, got)
		}
	}
}

func TestCDOpensANewConversationWithTheSameSettings(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	other := realDir(t)
	c.inspect(func(a *attachUI) {
		a.state.Model, a.state.Thinking, a.state.ReadOnly = "demo/team/m", "high", true
		a.openSession = func(_ context.Context, target sessionTarget) openedSession {
			return openedSession{client: newMemorySession(), hello: terminalapi.HelloResult{State: terminalapi.StateResult{Cwd: target.dir}}}
		}
	})
	c.say("/cd " + other)
	if code := callosumReceive(t, c.exit, "end of the old session"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	next := c.ui.nextUI
	if next == nil {
		t.Fatal("no session in the new directory")
	}
	defer next.closeSession()
	got := next.target
	if got.dir != other || got.resume != "" || got.model != "demo/team/m" || got.effort != "high" || !got.readOnly {
		t.Errorf("opened %+v", got)
	}
	if next.homeDir() != h.workspace {
		t.Errorf("plain /cd returns to %q, want %q", next.homeDir(), h.workspace)
	}
	if next.sessionDir() != other || next.state.SessionID != "" {
		t.Errorf("/new and /resume use %q, conversation %q", next.sessionDir(), next.state.SessionID)
	}
	if next.localSettings.Theme != c.ui.localSettings.Theme || next.header != c.ui.header {
		t.Error("the terminal settings changed")
	}
	if want := "cd '" + other + "' && axon --resume x"; next.resumeCommand("x") != want {
		t.Errorf("resume command = %q, want %q", next.resumeCommand("x"), want)
	}
	if !next.runCommand("restart", "") || next.restartHosted == nil || next.restartHosted.dir != other {
		t.Errorf("restart plan = %+v, want directory %s", next.restartHosted, other)
	}
	if after, err := os.Getwd(); err != nil || after != before {
		t.Errorf("the process moved from %q to %q (%v)", before, after, err)
	}
	if len(h.starts)+len(h.cancels) != 0 {
		t.Error("changing the directory started or cancelled a run")
	}
}

func TestCDJoinsTheHostOfTheNewWorkspace(t *testing.T) {
	old, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	h, _ := startCallosumHost(t)
	installFakeCallosum(t, h)
	c.inspect(func(a *attachUI) { a.openSession = openCallosumSession })
	c.say("/cd " + h.workspace)
	callosumReceive(t, c.exit, "end of the old session")
	next := c.ui.nextUI
	if next == nil {
		t.Fatal("no session in the new directory")
	}
	defer next.closeSession()
	if next.state.Cwd != h.workspace || next.state.SessionID != "" {
		t.Fatalf("state = %+v", next.state)
	}
	if err := next.client.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
	if req := callosumReceive(t, h.starts, "start"); req.ConversationID != "" || req.Workspace != h.workspace || req.Upstream != "demo" || req.Model != "m" {
		t.Errorf("start = %+v", req)
	}
	if len(old.starts) != 0 {
		t.Error("the old workspace received the prompt")
	}
}

func TestPlainCDReturnsToTheFirstDirectory(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "")
	home := realDir(t)
	opened := make(chan sessionTarget, 1)
	c.inspect(func(a *attachUI) {
		a.target.home = home
		a.openSession = func(_ context.Context, target sessionTarget) openedSession {
			opened <- target
			return openedSession{client: newMemorySession()}
		}
	})
	c.say("/cd " + h.workspace)
	if v := c.view(); !strings.Contains(v.transcript, "Already in") {
		t.Fatalf("no explanation:\n%s", v.transcript)
	}
	c.say("/cd")
	c.press(tui.Key{Name: "enter"})
	if got := callosumReceive(t, opened, "opened session"); got.dir != home || got.home != home {
		t.Fatalf("opened %+v, want %s", got, home)
	}
	callosumReceive(t, c.exit, "end of the old session")
	c.ui.nextUI.closeSession()
}

func openUntil(opening, release chan struct{}, late terminalSession) sessionOpener {
	return func(ctx context.Context, _ sessionTarget) openedSession {
		close(opening)
		select {
		case <-release:
			return openedSession{err: errors.New("no host there")}
		case <-ctx.Done():
			return openedSession{client: late}
		}
	}
}

func TestFailedCDKeepsTheSessionAndWhatWasTyped(t *testing.T) {
	for name, cancel := range map[string]bool{"failure": false, "cancellation": true} {
		t.Run(name, func(t *testing.T) {
			h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
			opening, release := make(chan struct{}), make(chan struct{})
			late := newMemorySession()
			c.inspect(func(a *attachUI) { a.openSession = openUntil(opening, release, late) })
			c.say("/cd " + realDir(t))
			callosumReceive(t, opening, "attempt to open")
			c.say("delete it")
			c.typeText("now")
			want := "no host there"
			if cancel {
				want = "Cancelled. Still in"
				c.press(tui.Key{Name: "esc"})
				if got := callosumReceive(t, late.calls, "close"); got.method != "close" {
					t.Fatalf("the abandoned session got %q", got.method)
				}
			} else {
				close(release)
			}
			v := c.await("the explanation", func(v shownView) bool { return strings.Contains(v.transcript, want) })
			expectInOrder(t, v.box, "delete it", "now")
			c.expectNoStart(h)
			c.inspect(func(a *attachUI) {
				if a.state.SessionID != "conv" || a.state.Cwd != h.workspace || a.nextUI != nil {
					t.Errorf("state = %+v", a.state)
				}
			})
			c.press(tui.Key{Name: "enter"})
			if req := callosumReceive(t, h.starts, "start"); req.ConversationID != "conv" {
				t.Errorf("start = %+v", req)
			}
		})
	}
}

func TestCDIsRefusedWhileWorkWouldBeLost(t *testing.T) {
	for name, prepare := range map[string]func(*attachUI){
		"running":         func(a *attachUI) { a.running = true },
		"sending":         func(a *attachUI) { a.sending = true },
		"changing model":  func(a *attachUI) { a.modelChanging = true },
		"follow-up":       func(a *attachUI) { a.localNext = []core.QueuedMessage{{Text: "next"}} },
		"recovered draft": func(a *attachUI) { a.queueDraft = []core.QueuedMessage{{Text: "draft"}} },
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := coreUI()
			a.client = &directorySession{paths: make(chan string, 1)}
			prepare(a)
			before := a.screen.NextSeq()
			a.submit("/cd /other", modeSend)
			if a.switchTo != nil || a.screen.NextSeq() == before {
				t.Errorf("switch %+v, or no explanation", a.switchTo)
			}
		})
	}
}

func TestCDToAMissingDirectoryKeepsTheSession(t *testing.T) {
	_, s := startCallosumSession(t)
	a, _ := coreUI()
	a.client = s
	a.state = terminalapi.StateResult{Cwd: s.c.Host().Workspace, SessionID: "conv"}
	a.submit("/cd missing", modeSend)
	rows, _ := a.screen.Transcript().View(80, 50)
	if a.switchTo != nil || a.state.SessionID != "conv" || !strings.Contains(plainText(rows), "Cannot change the directory") {
		t.Fatalf("switch %+v:\n%s", a.switchTo, plainText(rows))
	}
}
