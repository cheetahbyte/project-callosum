package main

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantCanTalkWhileProjectWorkStaysVisible(t *testing.T) {
	f := newFixture(t)
	assistant := f.assistant()
	rt := f.back.runtime(f.project)
	project, err := rt.CreateProject(t.Context(), "garden")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.AddProjectAgent(t.Context(), project.ID, assistant); err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer release()
	var requests atomic.Int32
	f.script = func(wire.StreamRequest) string {
		switch requests.Add(1) {
		case 1:
			return `{"role":"assistant","blocks":[{"type":"tool_call","callId":"w","name":"start_work","args":{"project":"garden","instructions":"Plant roses"}}],"stopReason":"tool_calls"}`
		case 2:
			return `{"role":"assistant","blocks":[{"type":"text","text":"Started planting."}],"stopReason":"stop"}`
		case 3:
			<-gate
			return `{"role":"assistant","blocks":[{"type":"text","text":"Roses planted."}],"stopReason":"stop"}`
		case 4:
			return `{"role":"assistant","blocks":[{"type":"text","text":"Still here."}],"stopReason":"stop"}`
		default:
			return `{"role":"assistant","blocks":[{"type":"text","text":"Garden report."}],"stopReason":"stop"}`
		}
	}
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Start gardening")
	w.shows("Started planting.")
	w.until("assignment", func() bool {
		w.Advance(assistantPoll)
		_, ok := w.Find("Open work in garden")
		return ok && requests.Load() == 3
	})
	w.send("Are you there?")
	w.shows("Still here.")
	w.click("Open work in garden")
	w.until("live activity", func() bool { w.Advance(2 * time.Second); return w.HasText("Waiting for the model") })
	release()
	w.until("answer without reopening", func() bool { w.Advance(2 * time.Second); return w.HasText("Roses planted.") })
	w.click("callo")
	w.until("report", func() bool { w.Advance(assistantPoll); return w.HasText("Garden report.") })
	if n := requests.Load(); n != 5 {
		t.Fatalf("provider saw %d requests", n)
	}
}

func TestReopenBackgroundCommand(t *testing.T) {
	f := newFixture(t)
	assistant := f.assistant()
	rt := f.back.runtime(f.project)
	project, err := rt.CreateProject(t.Context(), "garden")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.AddProjectAgent(t.Context(), project.ID, assistant); err != nil {
		t.Fatal(err)
	}
	defer f.write("release", "")
	var requests atomic.Int32
	f.script = func(wire.StreamRequest) string {
		switch requests.Add(1) {
		case 1:
			return `{"role":"assistant","blocks":[{"type":"tool_call","callId":"w","name":"start_work","args":{"project":"garden","instructions":"Check roses"}}],"stopReason":"tool_calls"}`
		case 3:
			return `{"role":"assistant","blocks":[{"type":"tool_call","callId":"c","name":"shell","args":{"command":"EXAMPLE_TOKEN=private-marker; while [ ! -f release ]; do sleep 0.1; done"}}],"stopReason":"tool_calls"}`
		default:
			return `{"role":"assistant","blocks":[{"type":"text","text":"Acknowledged."}],"stopReason":"stop"}`
		}
	}
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Check garden")
	w.until("assignment", func() bool {
		w.Advance(assistantPoll)
		_, ok := w.Find("Open work in garden")
		return ok && requests.Load() == 3
	})
	w.click("Open work in garden")
	w.until("running shell", func() bool { w.Advance(2 * time.Second); return w.HasText("Running a command") })
	if !w.HasText("while [ ! -f release ]") || w.HasText("private-marker") {
		t.Fatal("missing redacted background command")
	}
	f.write("release", "")
	w.until("finished", func() bool { w.Advance(2 * time.Second); return w.HasText("Acknowledged.") })
	if w.HasText("while [ ! -f release ]") {
		t.Error("stale background command")
	}
}
