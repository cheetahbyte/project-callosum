package rpc

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

// clientFold is what a client does with the events after a state result.
type clientFold struct {
	text, thinking string
	streaming      []string
	running        []string // call IDs
}

func (c *clientFold) apply(t *testing.T, f map[string]any) {
	t.Helper()
	data, _ := f["data"].(map[string]any)
	switch f["kind"] {
	case "delta":
		switch data["kind"] {
		case "text":
			c.text += data["text"].(string)
		case "thinking":
			c.thinking += data["text"].(string)
		case "tool_call":
			c.streaming = append(c.streaming, data["text"].(string))
		}
	case "assistant", "retry":
		c.text, c.thinking, c.streaming = "", "", nil
	case "run_start", "run_end":
		c.text, c.thinking, c.streaming, c.running = "", "", nil, nil
	case "tool_start":
		c.running = append(c.running, data["call"].(map[string]any)["call_id"].(string))
	case "tool_end":
		id := data["call"].(map[string]any)["call_id"].(string)
		for i, r := range c.running {
			if r == id {
				c.running = append(c.running[:i], c.running[i+1:]...)
				break
			}
		}
	}
}

func liveFrom(t *testing.T, state map[string]any) clientFold {
	t.Helper()
	b, _ := json.Marshal(state["live"])
	var l liveState
	if err := json.Unmarshal(b, &l); err != nil || state["live"] == nil {
		t.Fatalf("live: %v %v", state["live"], err)
	}
	c := clientFold{text: l.Text, thinking: l.Thinking, streaming: l.StreamingCalls}
	for _, r := range l.RunningCalls {
		c.running = append(c.running, *r.Call.CallID)
	}
	return c
}

func textOf(m map[string]any, kind string) (string, []string) {
	var text strings.Builder
	var calls []string
	for _, b := range m["blocks"].([]any) {
		b := b.(map[string]any)
		switch b["type"] {
		case kind:
			text.WriteString(b["text"].(string))
		case "tool_call":
			calls = append(calls, b["name"].(string))
		}
	}
	return text.String(), calls
}

// A state request mid-reply, folded with the frames that follow it, yields the
// final assistant message, whichever way the request races the stream.
func TestStateLiveReplyFoldsToAssistant(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, cut := range []int{0, 3, 7} { // events emitted before the pause
		s := newDriverRuntime(t)
		var options app.Options
		paused, resume, toolRunning, toolDone := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
		answered := make(chan struct{})
		call := core.Block{Type: core.BlockToolCall, CallID: "c1", Name: "read", Args: json.RawMessage(`{"path":"a"}`)}
		final := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
			{Type: core.BlockThinking, Text: "plan it"}, {Type: core.BlockText, Text: "Hello there"}, call,
		}}
		stream := []core.Event{
			{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "lost"}},
			{Kind: core.EvRetry, Text: "retrying"},
			{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaThinking, Text: "plan"}},
			{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaThinking, Text: " it"}},
			{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "Hel"}},
			{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "lo "}},
			{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "there"}},
			{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaToolCall, Text: "read"}},
		}
		s.run = func(_ context.Context, _ core.QueuedMessage) error {
			emit := options.Sink.Emit
			emit(core.Event{Kind: core.EvRunStart})
			for _, e := range stream[:cut] {
				emit(e)
			}
			close(paused)
			<-resume
			for _, e := range stream[cut:] { // races the state request
				emit(e)
			}
			<-answered // the final message must follow the state reply
			m := final
			emit(core.Event{Kind: core.EvAssistant, Message: &m})
			c := call
			emit(core.Event{Kind: core.EvToolStart, Call: &c})
			close(toolRunning)
			<-toolDone
			emit(core.Event{Kind: core.EvToolEnd, Call: &c, Message: &core.Message{Role: core.RoleTool, CallID: "c1"}})
			emit(core.Event{Kind: core.EvRunEnd})
			return nil
		}
		p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) {
			options = o
			return s, nil
		}, nil)
		if p.hello()["state"].(map[string]any)["live"] != nil {
			t.Fatal("idle hello reported live work")
		}
		p.success(p.request("prompt", `{"text":"hi"}`))
		p.notification("operation_started", nil)
		waitDriverSignal(t, paused)
		id := p.request("state", `{}`)
		close(resume)
		// Frames before the reply are inside its snapshot.
		var state map[string]any
		for state == nil {
			if f := awaitDriver(t, p.out); f["id"] == float64(id) {
				state = f["result"].(map[string]any)
			}
		}
		close(answered)
		fold := liveFrom(t, state)
		var assistant map[string]any
		for assistant == nil {
			f := awaitDriver(t, p.out)
			if f["kind"] == "assistant" {
				assistant = f["data"].(map[string]any)["message"].(map[string]any)
				break
			}
			fold.apply(t, f)
		}
		thinking, _ := textOf(assistant, "thinking")
		text, calls := textOf(assistant, "text")
		if fold.text != text || fold.thinking != thinking || !reflect.DeepEqual(fold.streaming, calls) {
			t.Fatalf("cut %d: folded %+v, final text %q thinking %q calls %v", cut, fold, text, thinking, calls)
		}

		// A running call is in the snapshot until its tool_end.
		waitDriverSignal(t, toolRunning)
		p.notification("event", map[string]any{"kind": "tool_start"})
		running := liveFrom(t, p.success(p.request("state", `{}`)))
		if running.text != "" || len(running.streaming) != 0 || !reflect.DeepEqual(running.running, []string{"c1"}) {
			t.Fatalf("cut %d: running snapshot %+v", cut, running)
		}
		close(toolDone)
		p.notification("event", map[string]any{"kind": "tool_end"})
		p.notification("event", map[string]any{"kind": "run_end"})
		p.notification("operation_finished", map[string]any{"outcome": "completed"})
		if idle := p.success(p.request("state", `{}`)); idle["live"] != nil || idle["running"] != false {
			t.Fatalf("cut %d: settled state %v", cut, idle)
		}
		p.shutdown()
	}
}
