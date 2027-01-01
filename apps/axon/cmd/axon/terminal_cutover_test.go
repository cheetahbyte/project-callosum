package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
	"github.com/cheetahbyte/project-callosum/client"
)

func startIdleCallosum(t *testing.T, term *tui.Terminal, resume string) (*callosumHost, *conversation) {
	t.Helper()
	h, s := startCallosumSession(t)
	isolateHomes(t)
	h.latest = client.Snapshot{RunID: "old", ConversationID: "conv", Status: client.StatusEnded, Upstream: "demo", Model: "m"}
	target := sessionTarget{dir: h.workspace, resume: resume}
	hello, err := s.hello(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	return h, converseOn(t, term, &memorySession{notes: s.notes}, s, target, hello.State)
}

func (c *conversation) pickerRows() string {
	c.t.Helper()
	var rows string
	c.inspect(func(a *attachUI) {
		if a.picker != nil {
			rows = plainText(a.picker.RenderMenu(80, 20))
		}
	})
	return rows
}

func TestResumeListsTheHostsConversationsAndOpensTheChosenOne(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	now := time.Now()
	h.mu.Lock()
	h.saved = []client.ConversationSummary{
		{ID: "conv", Workspace: h.workspace, Title: "the current one", Updated: now},
		{ID: "newer", Workspace: h.workspace, Title: "fix the parser", Updated: now.Add(-time.Hour)},
		{ID: "older", Workspace: h.workspace, Title: "write the docs", Updated: now.Add(-2 * time.Hour)},
	}
	h.mu.Unlock()
	opened := make(chan sessionTarget, 1)
	next := newMemorySession()
	c.inspect(func(a *attachUI) {
		a.openSession = func(_ context.Context, target sessionTarget) openedSession {
			opened <- target
			return openedSession{client: next, hello: terminalapi.HelloResult{State: terminalapi.StateResult{SessionID: target.resume}}}
		}
	})
	c.say("/resume")
	c.await("the picker", func(shownView) bool { return c.pickerRows() != "" })
	rows := c.pickerRows()
	expectInOrder(t, rows, "fix the parser", "write the docs")
	if strings.Contains(rows, "the current one") {
		t.Fatalf("the picker offers the current conversation:\n%s", rows)
	}
	c.press(tui.Key{Name: "down"})
	c.press(tui.Key{Name: "enter"})
	if got := callosumReceive(t, opened, "opened session"); got.resume != "older" || got.dir != h.workspace {
		t.Fatalf("opened %+v, want conversation older in %s", got, h.workspace)
	}
	if code := callosumReceive(t, c.exit, "end of the old session"); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if c.ui.nextUI == nil || c.ui.nextUI.state.SessionID != "older" {
		t.Fatalf("next session = %+v", c.ui.nextUI)
	}
	c.ui.nextUI.closeSession()
	if len(h.starts) != 0 {
		t.Error("resuming started a run")
	}
}

func TestResumeWithoutOtherConversationsSaysSo(t *testing.T) {
	_, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	c.say("/resume")
	c.await("the notice", func(v shownView) bool {
		return strings.Contains(v.transcript, "No other conversation in this directory.")
	})
	if rows := c.pickerRows(); rows != "" {
		t.Fatalf("an empty picker opened:\n%s", rows)
	}
}

func TestNewOpensAnEmptyConversation(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	opened := make(chan sessionTarget, 1)
	c.inspect(func(a *attachUI) {
		a.openSession = func(_ context.Context, target sessionTarget) openedSession {
			opened <- target
			return openedSession{client: newMemorySession()}
		}
	})
	c.say("/new")
	if got := callosumReceive(t, opened, "opened session"); got.resume != "" || got.dir != h.workspace || got.model != "demo/m" {
		t.Fatalf("opened %+v, want a new conversation with the same model", got)
	}
	callosumReceive(t, c.exit, "end of the old session")
	c.ui.nextUI.closeSession()
}

func TestSwitchingIsRefusedDuringARun(t *testing.T) {
	for _, name := range []string{"/new", "/resume"} {
		t.Run(name, func(t *testing.T) {
			h, c := startCallosumConversation(t)
			c.inspect(func(a *attachUI) {
				a.openSession = func(context.Context, sessionTarget) openedSession {
					t.Error("opened another session")
					return openedSession{err: context.Canceled}
				}
			})
			c.say(name)
			if v := c.view(); !strings.Contains(v.transcript, "Wait for the current run to finish before "+name+".") || v.status != "working" {
				t.Fatalf("%s during a run: %+v", name, v)
			}
			if rows := c.pickerRows(); rows != "" {
				t.Fatalf("a picker opened:\n%s", rows)
			}
			h.frames <- completed(1)
			c.await("the end", func(v shownView) bool { return v.status == "done" })
		})
	}
}

func TestSwitchingIsRefusedWhileARunStarts(t *testing.T) {
	for _, name := range []string{"/new", "/resume"} {
		a, _ := coreUI()
		a.client = &callosumSession{}
		a.sending = true
		a.submit(name, modeSteer)
		if a.switchTo != nil || a.picker != nil || a.screen.NextSeq() == 0 || a.editor.Text() != "" {
			t.Errorf("%s while a run starts: switch %+v, draft %q", name, a.switchTo, a.editor.Text())
		}
	}
}

func (c *conversation) expectRestart(want ...string) {
	c.t.Helper()
	if code := callosumReceive(c.t, c.exit, "exit"); code != 0 {
		c.t.Fatalf("exit code %d", code)
	}
	exe, err := os.Executable()
	if err != nil {
		c.t.Fatal(err)
	}
	if plan := c.ui.restartHosted; plan == nil || !slices.Equal(plan.argv, append([]string{exe}, want...)) {
		c.t.Fatalf("restart plan = %+v, want arguments %q", plan, want)
	}
}

func TestRestartBeforeTheFirstPromptStartsANewConversation(t *testing.T) {
	_, c := startIdleCallosum(t, &tui.Terminal{}, "")
	c.say("/restart")
	c.expectRestart()
}

func TestRestartDuringTheFirstRunResumesItsConversation(t *testing.T) {
	h, c := startCallosumConversation(t)
	c.await("the conversation ID", func(v shownView) bool { return strings.Contains(v.transcript, "Callosum conversation conv") })
	c.await("its adoption", func(shownView) bool {
		var id string
		c.inspect(func(a *attachUI) { id = a.state.SessionID })
		return id == "conv"
	})
	c.say("/restart")
	c.expectRestart("--resume", "conv", "--model", "demo/m")
	if len(h.cancels) != 0 {
		t.Error("restarting cancelled the run")
	}
}

func TestStateChangeTellsTheTerminalItsConversation(t *testing.T) {
	a := hostedShortcutUI()
	a.notify(terminalapi.Notification{Type: "state_changed", StateChanged: &terminalapi.StateChangedEvent{SessionID: "conv", Model: "demo/m"}})
	a.notify(terminalapi.Notification{Type: "state_changed", StateChanged: &terminalapi.StateChangedEvent{Model: "demo/n"}})
	if a.state.SessionID != "conv" || a.state.Model != "demo/n" {
		t.Fatalf("state = %+v", a.state)
	}
}

func TestRestartIsRefusedWhileARunStarts(t *testing.T) {
	for name, prepare := range map[string]func(*attachUI){
		"prompt not accepted yet": func(a *attachUI) { a.sending, a.state.SessionID = true, "conv" },
		"conversation not known":  func(a *attachUI) { a.running = true },
		"first prompt on its way": func(a *attachUI) { a.sending = true },
	} {
		t.Run(name, func(t *testing.T) {
			a := hostedShortcutUI()
			prepare(a)
			a.submit("/restart", modeSteer)
			if a.quitting || a.restartHosted != nil {
				t.Fatal("/restart left a run that is still starting")
			}
			rows, _ := a.screen.Transcript().View(80, 50)
			if !strings.Contains(plainText(rows), "still starting") {
				t.Fatalf("no explanation: %q", plainText(rows))
			}
		})
	}
}

func TestRestartAsksBeforeDroppingFollowUps(t *testing.T) {
	_, c := startCallosumConversation(t)
	c.await("the conversation ID", func(shownView) bool {
		var id string
		c.inspect(func(a *attachUI) { id = a.state.SessionID })
		return id != ""
	})
	c.followUp("two")
	c.say("/restart")
	if v := c.view(); !strings.Contains(v.transcript, "1 unsent follow-up") || !strings.Contains(c.queueText(), "two") {
		t.Fatalf("no warning, or the follow-up is gone:\n%s", v.transcript)
	}
	c.say("/restart")
	c.expectRestart("--resume", "conv", "--model", "demo/m")
}

func TestCallosumSessionCompletesFiles(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "")
	writeHostedFile(t, h.workspace, "reports/quarterly.txt")
	c.typeText("read @quart")
	c.await("the file menu", func(shownView) bool {
		var rows string
		c.inspect(func(a *attachUI) {
			if a.menu != nil {
				rows = plainText(a.menu.RenderMenu(80, 10))
			}
		})
		return strings.Contains(rows, "reports/quarterly.txt")
	})
	c.press(tui.Key{Name: "enter"})
	if v := c.view(); !strings.Contains(v.box, "read @reports/quarterly.txt") {
		t.Fatalf("box = %q", v.box)
	}
	c.expectNoStart(h)
	c.press(tui.Key{Name: "enter"})
	c.expectStart(h, "read @reports/quarterly.txt ")
}

func TestCallosumSessionSelectsAndCopiesText(t *testing.T) {
	master, term := openTestTerminal(t)
	h, c := startIdleCallosum(t, term, "")
	c.say("one")
	c.expectStart(h, "one")
	h.frames <- textFrame(1, "Selectable words.\n\n")
	c.await("the reply", func(v shownView) bool { return strings.Contains(v.transcript, "Selectable words.") })
	col, row := -1, -1
	c.inspect(func(a *attachUI) {
		a.screen.Paint()
		rows, _ := a.screen.Transcript().View(80, 24)
		for y, line := range plain(rows) {
			if before, _, ok := strings.Cut(line, "Selectable"); ok {
				col, row = tui.TextWidth(before)+tui.Margin(a.width), y
			}
		}
	})
	if row < 0 {
		t.Fatal("the reply is not on the screen")
	}
	click := tui.Click{Col: col + 2, Row: row}
	release := click
	release.Release = true
	for range 2 {
		c.press(tui.Key{Click: &click})
		c.press(tui.Key{Click: &release})
	}
	var hint string
	c.inspect(func(a *attachUI) { hint = a.attachHint })
	if hint != "copied 1 line" {
		t.Fatalf("hint = %q after a double click at %d,%d", hint, click.Col, click.Row)
	}
	master.expect(t, "\x1b]52;c;U2VsZWN0YWJsZQ==\x07")
	c.press(tui.Key{Name: "esc"})
	c.inspect(func(a *attachUI) { hint = a.attachHint })
	if v := c.view(); hint != "" || v.status != "working" || len(h.cancels) != 0 {
		t.Fatalf("Esc on a selection: hint %q, status %q, %d cancellations", hint, v.status, len(h.cancels))
	}
}

func TestCallosumSessionEditsThePromptInAnEditor(t *testing.T) {
	_, term := openTestTerminal(t)
	h, c := startIdleCallosum(t, term, "")
	dir := t.TempDir()
	editor := filepath.Join(dir, "editor")
	script := "#!/bin/sh\npwd > '" + dir + "/cwd'\nprintf ' and ship\\n' >> \"$1\"\n"
	if err := os.WriteFile(editor, []byte(script), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Setenv("VISUAL", editor)
	c.typeText("review")
	c.press(tui.Key{Name: "ctrl+g"})
	c.await("the edited prompt", func(v shownView) bool { return strings.Contains(v.box, "review and ship") })
	if got, err := os.ReadFile(filepath.Join(dir, "cwd")); err != nil || strings.TrimSpace(string(got)) != h.workspace {
		t.Errorf("the editor ran in %q (%v), want %s", got, err, h.workspace)
	}
	c.press(tui.Key{Name: "enter"})
	c.expectStart(h, "review and ship")
}
