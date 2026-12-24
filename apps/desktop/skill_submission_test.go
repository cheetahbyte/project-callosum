package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestProjectChatSubmitsSkillForOneTurn(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.project, ".agents/skills/review"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(".agents/skills/review/SKILL.md", "---\nname: review\ndescription: Review the checkout\n---\nDESKTOP_REVIEW_BODY\n")
	requests := make(chan wire.StreamRequest, 4)
	f.script = func(req wire.StreamRequest) string {
		requests <- req
		return `{"role":"assistant","blocks":[{"type":"text","text":"OK"}],"stopReason":"stop"}`
	}
	w := f.open()
	w.shows("What should we build")
	c := w.app.current.Peek()
	c.draft.Set("/skill:review check  this\nplease")
	w.app.submit(c)
	w.until("first reply", func() bool { return c.id.Peek() != "" && c.live.Peek() == nil })
	readRequest := func() wire.StreamRequest {
		t.Helper()
		select {
		case req := <-requests:
			return req
		default:
			t.Fatal("turn ended without a model request")
			return wire.StreamRequest{}
		}
	}
	first := readRequest()
	if !strings.Contains(first.Request.System, "<skill name=\"review\" source=\"project\">\nDESKTOP_REVIEW_BODY\n</skill>") {
		t.Fatalf("selected skill missing from system context: %q", first.Request.System)
	}
	c.draft.Set("Go on")
	w.app.submit(c)
	w.until("second reply", func() bool { return c.live.Peek() == nil })
	second := readRequest()
	if strings.Contains(second.Request.System, "DESKTOP_REVIEW_BODY") {
		t.Fatal("ordinary message replayed selected skill")
	}
	view, err := f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(view.Turns) != 2 || view.Turns[0].Prompt != "check  this\nplease" || view.Turns[1].Prompt != "Go on" {
		t.Fatalf("saved conversation: %+v, %v", view, err)
	}
}

func TestProjectChatKeepsIncompleteAndRefusedSkillDrafts(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.shows("What should we build")
	c := w.app.current.Peek()
	for _, draft := range []string{"/skill", "/skill:", "/skill:review", "/skill review "} {
		c.draft.Set(draft)
		w.app.submit(c)
		if c.draft.Peek() != draft || c.live.Peek() != nil || c.problem.Peek() == "" {
			t.Fatalf("incomplete command %q was not refused in the composer", draft)
		}
	}
	const missing = "  /skill:missing  Keep this\nexactly.  "
	c.draft.Set(missing)
	w.app.submit(c)
	w.until("skill refusal", func() bool {
		return strings.HasPrefix(c.problem.Peek(), "Not sent.") && strings.Contains(c.problem.Peek(), "missing")
	})
	if c.draft.Peek() != missing || c.live.Peek() != nil || len(c.turns.Peek()) != 0 || c.id.Peek() != "" {
		t.Fatalf("runtime refusal lost the command or left a turn: draft %q, conversation %q", c.draft.Peek(), c.id.Peek())
	}
}

func TestProjectChatDoesNotSteerWithSkillCommand(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.shows("What should we build")
	c := w.app.current.Peek()
	c.draft.Set("First")
	w.app.submit(c)
	w.until("live run", func() bool { return c.live.Peek() != nil && c.live.Peek().runID != "" })
	const draft = "/skill review Do not steer"
	c.draft.Set(draft)
	w.app.submit(c)
	if c.draft.Peek() != draft || !strings.Contains(c.problem.Peek(), "current reply") {
		t.Fatalf("live run did not block the skill command: draft %q, problem %q", c.draft.Peek(), c.problem.Peek())
	}
	release()
	w.until("completed run", func() bool { return c.live.Peek() == nil })
	view, err := f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(view.Turns) != 1 || len(view.Turns[0].Steering) != 0 {
		t.Fatalf("skill command reached the live run: %+v, %v", view, err)
	}
}
