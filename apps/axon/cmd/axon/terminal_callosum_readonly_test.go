package main

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func (c *conversation) readOnly() bool {
	c.t.Helper()
	var on bool
	c.inspect(func(a *attachUI) { on = a.state.ReadOnly })
	return on
}

func TestReadOnlyCommandRestrictsTheNextTurnsUntilToggledOff(t *testing.T) {
	h, s := startCallosumSession(t)
	isolateHomes(t)
	s.axonHome = "/axon-home"
	c := converseOn(t, &tui.Terminal{}, &memorySession{notes: s.notes}, s, sessionTarget{dir: h.workspace}, terminalapi.StateResult{Cwd: h.workspace, RuntimeUpdates: true})

	c.say("/ro")
	c.await("read-only mode", func(shownView) bool { return c.readOnly() })
	c.expectNoStart(h)
	for i, prompt := range []string{"look", "look again"} {
		c.say(prompt)
		if req := c.expectStart(h, prompt); !req.ReadOnly || req.Background || req.AxonMCP != "" || !req.Retain {
			t.Fatalf("read-only turn %d = %+v", i, req)
		}
		h.frames <- completed(1)
		c.await("the end", func(v shownView) bool { return v.status == "done" })
		if !c.readOnly() {
			t.Fatal("a turn hid read-only mode")
		}
	}

	c.say("/ro")
	c.await("ordinary mode", func(shownView) bool { return !c.readOnly() })
	c.say("change")
	if req := c.expectStart(h, "change"); req.ReadOnly || !req.Background || req.AxonMCP != "/axon-home" {
		t.Fatalf("ordinary turn = %+v", req)
	}
}

func TestReadOnlyCommandIsRefusedDuringATurn(t *testing.T) {
	_, c := startCallosumConversation(t)
	c.say("/ro")
	c.await("the refusal", func(v shownView) bool {
		return strings.Contains(v.transcript, "before changing read-only mode")
	})
	if c.readOnly() {
		t.Fatal("a turn that can change files is shown as read-only")
	}
}

func TestReadOnlyModeCannotChangeWhileAStartIsUnconfirmed(t *testing.T) {
	h, s := startCallosumSession(t)
	h.mu.Lock()
	h.dropStart = 2
	h.mu.Unlock()
	if err := s.Prompt(t.Context(), "one", nil); err == nil {
		t.Fatal("an unanswered start succeeded")
	}
	if err := s.SetReadOnly(t.Context(), true); err == nil {
		t.Fatal("read-only mode changed although resending starts a turn that can change files")
	}
	if err := s.Prompt(t.Context(), "one", nil); err != nil {
		t.Fatal(err)
	}
}

func TestClosedSessionRefusesReadOnlyMode(t *testing.T) {
	_, s := startCallosumSession(t)
	_ = s.Close()
	if err := s.SetReadOnly(t.Context(), true); err == nil {
		t.Fatal("a closed session changed its mode")
	}
}

func TestReadOnlyModeSurvivesRestart(t *testing.T) {
	a := attachUI{state: terminalapi.StateResult{SessionID: "conv", ReadOnly: true}}
	if !a.runCommand("restart", "") || a.restartHosted == nil {
		t.Fatal("/restart did not request client replacement")
	}
	got, err := parseLaunch(a.restartHosted.argv[1:], io.Discard)
	if want := (launch{resume: "conv", readOnly: true}); err != nil || got != want {
		t.Fatalf("restart launches %+v, %v; want %+v", got, err, want)
	}
	h, s := startCallosumSession(t)
	hello, err := s.hello(t.Context(), sessionTarget{dir: h.workspace, readOnly: got.readOnly})
	if err != nil || !hello.State.ReadOnly {
		t.Fatalf("restarted session = %+v, %v", hello.State, err)
	}
	if err := s.Prompt(t.Context(), "look", nil); err != nil {
		t.Fatal(err)
	}
	if req := callosumReceive(t, h.starts, "start"); !req.ReadOnly {
		t.Fatalf("restarted turn = %+v", req)
	}
}

func TestReadOnlyModeCarriesToTheNextSession(t *testing.T) {
	h, c := startIdleCallosum(t, &tui.Terminal{}, "conv")
	opened := make(chan sessionTarget, 1)
	c.inspect(func(a *attachUI) {
		a.openSession = func(_ context.Context, target sessionTarget) openedSession {
			opened <- target
			return openedSession{client: newMemorySession()}
		}
	})
	c.say("/ro")
	c.await("read-only mode", func(shownView) bool { return c.readOnly() })
	c.say("/new")
	if got := callosumReceive(t, opened, "the new session"); !got.readOnly || got.dir != h.workspace {
		t.Fatalf("/new opened %+v", got)
	}
}
