package main

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantHandoffWhileWorking(t *testing.T) {
	f := newFixture(t)
	id := f.assistant()
	rt := f.back.runtime(f.project)
	p, err := rt.CreateProject(t.Context(), "garden")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.AddProjectAgent(t.Context(), p.ID, id); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	var calls atomic.Int32
	f.mu.Lock()
	f.script = func(wire.StreamRequest) string {
		switch calls.Add(1) {
		case 1:
			return `{"role":"assistant","blocks":[{"type":"tool_call","callId":"w","name":"start_work","args":{"project":"garden","instructions":"Plant roses","worktree":true,"branch":"feat/roses"}}],"stopReason":"tool_calls"}`
		case 2:
			return `{"role":"assistant","blocks":[{"type":"text","text":"Started planting."}],"stopReason":"stop"}`
		case 3:
			<-gate
		}
		return doneReply
	}
	f.mu.Unlock()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Start gardening")
	c := w.app.current.Peek()
	w.until("running assignment", func() bool { return calls.Load() == 3 && c.live.Peek() == nil && !c.loading.Peek() })
	for range 3 {
		w.Advance(time.Second)
		w.until("handoff refresh", func() bool { return !c.loading.Peek() })
	}
	if _, ok := w.Find("Open work in garden"); !ok || w.HasText("Thinking") {
		t.Fatal("new worktree missing before the regular assistant poll")
	}
	saved := c.turns.Peek()[0]
	// Older hosts keep the parent stream open until all project work ends.
	live := newTurn(saved.id+1, saved.prompt)
	live.sent, live.started, live.runID = saved.sent, w.app.ui.Now(), saved.runID
	live.setText("Started planting.")
	detached := false
	live.stopFollowing = func() { detached = true }
	c.turns.Set([]*turn{live})
	w.app.begin(c, live)
	w.shows("Thinking")
	c.draft.Set("another question")
	w.Advance(assistantPoll)
	w.until("assistant handoff", func() bool { return detached })
	if _, ok := w.Find("Open work in garden"); !ok || w.HasText("Thinking") || !detached || c.live.Peek() != nil {
		t.Fatalf("worker running, original window Thinking=%v link=%v detached=%v", w.HasText("Thinking"), ok, detached)
	}
	if calls.Load() != 3 || c.draft.Peek() != "another question" {
		t.Fatal("handoff sent another message or lost the draft")
	}
	w.click("Open work in garden")
	w.until("running work in the linked chat", func() bool { return w.HasText("Plant roses") })
	release()
	w.until("project finished", func() bool { w.Advance(2 * time.Second); return w.HasText("All done.") })
}
