package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func transferHost(t *testing.T, step func(int, wire.Request) string) (*runtime.Runtime, func() *runtime.Runtime, *scripted) {
	t.Helper()
	gateway := newScripted(t, step)
	_, workspace, dataDir := host(t, runtime.Seams{})
	env := map[string]string{"SOMA_URL": gateway.srv.URL, "SOMA_TOKEN": "fixture-token", "SOMA_UPSTREAM": "fixture", "SOMA_MODEL": "test-model"}
	open := func() *runtime.Runtime {
		return runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Environment: func(key string) string { return env[key] }})
	}
	return open(), open, gateway
}

func requestText(t *testing.T, req wire.Request) string {
	t.Helper()
	raw, err := json.Marshal(req.Messages)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCompactionReplacesEarlierTurnsInContextAndKeepsHistory(t *testing.T) {
	rt, reopen, gateway := transferHost(t, func(n int, _ wire.Request) string {
		return answer([]string{strings.Repeat("LONG-ANSWER ", 400), "SUMMARY-ONE", "after one", strings.Repeat("MORE ", 400), "SUMMARY-TWO", "after two"}[n])
	})
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "FIRST-PROMPT"})
	id := first.ConversationID
	got, err := rt.CompactConversation(deadline(t), id, "keep the FOCUS")
	if err != nil || got.Summary != "SUMMARY-ONE" || got.ThroughRunID != first.RunID || got.AfterBytes >= got.BeforeBytes {
		t.Fatalf("compaction = %+v, %v", got, err)
	}
	sent := gateway.requests()[1]
	if text := requestText(t, sent); len(sent.Tools) != 0 || !strings.Contains(text, "FIRST-PROMPT") || !strings.Contains(text, "LONG-ANSWER") || !strings.Contains(text, "keep the FOCUS") {
		t.Errorf("summary request = %s", text)
	}
	usage, err := rt.ReadContext(t.Context(), id)
	if err != nil || usage.Bytes != got.AfterBytes || usage.LastRequest != nil {
		t.Errorf("context = %+v, %v; want %d bytes", usage, err, got.AfterBytes)
	}
	if _, err = rt.CompactConversation(deadline(t), id, ""); !errors.Is(err, runtime.ErrNothingToCompact) || len(gateway.requests()) != 2 {
		t.Errorf("compacting again = %v after %d requests", err, len(gateway.requests()))
	}

	rt = reopen()
	lifeComplete(t, rt, runtime.Request{Conversation: id, Prompt: "SECOND-PROMPT"})
	if text := requestText(t, gateway.requests()[2]); strings.Contains(text, "FIRST-PROMPT") || strings.Contains(text, "LONG-ANSWER") || !strings.Contains(text, "SUMMARY-ONE") || !strings.Contains(text, "SECOND-PROMPT") {
		t.Errorf("continuation = %s", text)
	}
	lifeComplete(t, rt, runtime.Request{Conversation: id, Prompt: "THIRD-PROMPT"})
	if _, err = rt.CompactConversation(deadline(t), id, ""); err != nil {
		t.Fatal(err)
	}
	if text := requestText(t, gateway.requests()[4]); !strings.Contains(text, "SUMMARY-ONE") || !strings.Contains(text, "THIRD-PROMPT") || strings.Contains(text, "FIRST-PROMPT") {
		t.Errorf("second summary request = %s", text)
	}
	lifeComplete(t, rt, runtime.Request{Conversation: id, Prompt: "FOURTH-PROMPT"})
	if text := requestText(t, gateway.requests()[5]); strings.Contains(text, "SUMMARY-ONE") || !strings.Contains(text, "SUMMARY-TWO") {
		t.Errorf("continuation after the second compaction = %s", text)
	}
	page, err := rt.ReadTurnsPage(t.Context(), id, 0, 10)
	if err != nil || len(page.Turns) != 4 || page.Turns[0].Prompt != "FIRST-PROMPT" || !strings.Contains(page.Turns[0].Answer, "LONG-ANSWER") {
		t.Fatalf("history = %+v, %v", page, err)
	}
	for i, want := range []bool{true, false, true, false} {
		if page.Turns[i].Compacted != want {
			t.Errorf("turn %d compacted = %t, want %t", i+1, page.Turns[i].Compacted, want)
		}
	}
}

func TestFailedCompactionChangesNothing(t *testing.T) {
	long := strings.Repeat("x", 3000)
	for name, reply := range map[string]string{
		"provider error": "error:no quota", "larger summary": answer(strings.Repeat("y", 9000)),
		"cut summary": `{"role":"assistant","blocks":[{"type":"text","text":"half"}],"stopReason":"length"}`,
	} {
		t.Run(name, func(t *testing.T) {
			rt, _, gateway := transferHost(t, func(n int, _ wire.Request) string {
				if n == 1 {
					return reply
				}
				return answer(long)
			})
			_, first := lifeComplete(t, rt, runtime.Request{Prompt: "one"})
			if _, err := rt.CompactConversation(deadline(t), first.ConversationID, ""); err == nil {
				t.Fatal("the compaction succeeded")
			} else if _, ok := errors.AsType[*inference.SummaryError](err); !ok {
				t.Errorf("error = %v", err)
			}
			lifeComplete(t, rt, runtime.Request{Conversation: first.ConversationID, Prompt: "two"})
			if !strings.Contains(requestText(t, gateway.requests()[2]), long) {
				t.Error("the continuation lost the earlier answer")
			}
		})
	}
}

func TestCancelledCompactionChangesNothing(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	rt, _, _ := transferHost(t, func(n int, _ wire.Request) string {
		if n == 1 {
			close(entered)
			<-release
		}
		return answer(strings.Repeat("z", 3000))
	})
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "one"})
	before, err := rt.ReadContext(t.Context(), first.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(deadline(t))
	go func() { <-entered; cancel() }()
	_, err = rt.CompactConversation(ctx, first.ConversationID, "")
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if after, err := rt.ReadContext(t.Context(), first.ConversationID); err != nil || after.Bytes != before.Bytes {
		t.Errorf("context = %+v, %v; want %d bytes", after, err, before.Bytes)
	}
}

func TestSummariesRefuseWorkingConversation(t *testing.T) {
	g := lifeNewGate()
	rt, reopen, gateway := transferHost(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold}, g)
	id, other := run.seen.accepted(t).ConversationID, reopen()
	if _, err := other.CompactConversation(deadline(t), id, ""); !errors.Is(err, runtime.ErrConversationInUse) {
		t.Errorf("compaction = %v", err)
	}
	if _, err := other.SummarizeHandoff(deadline(t), id, ""); !errors.Is(err, runtime.ErrConversationInUse) {
		t.Errorf("handoff = %v", err)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want only the run's", n)
	}
}

func TestHandoffFromSummaryStartsALinkedConversation(t *testing.T) {
	rt, reopen, gateway := transferHost(t, func(n int, _ wire.Request) string {
		return answer([]string{"OLD-ANSWER", "HANDOFF-SUMMARY", "continued", "again"}[n])
	})
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "OLD-PROMPT"})
	view, err := rt.SummarizeHandoff(deadline(t), first.ConversationID, "")
	if err != nil || view.Summary != "HANDOFF-SUMMARY" || view.ID != first.ConversationID {
		t.Fatalf("summary = %+v, %v", view, err)
	}
	_, next := lifeComplete(t, rt, runtime.Request{Prompt: "go on", HandoffOf: first.ConversationID, HandoffSummary: view.Summary})
	if next.ConversationID == first.ConversationID || next.HandoffOf != first.ConversationID {
		t.Fatalf("handoff = %+v", next)
	}
	rt = reopen()
	lifeComplete(t, rt, runtime.Request{Prompt: "and on", Conversation: next.ConversationID})
	for _, req := range gateway.requests()[2:] {
		if text := requestText(t, req); !strings.Contains(text, "HANDOFF-SUMMARY") || strings.Contains(text, "OLD-PROMPT") || strings.Contains(text, "OLD-ANSWER") {
			t.Errorf("request = %s", text)
		}
	}
	if turns, err := rt.Turns(t.Context(), first.ConversationID); err != nil || len(turns) != 1 || turns[0].Answer != "OLD-ANSWER" {
		t.Errorf("source = %+v, %v", turns, err)
	}
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "go on", HandoffSummary: "text"}, nil); err == nil {
		t.Error("a summary without its conversation was accepted")
	}
}

func TestSummariesKeepUnknownEffects(t *testing.T) {
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("w1", "write", `{"path":"a.txt","content":"x"}`))
		}
		return answer("SUMMARY")
	})
	crashing, workspace, dataDir := host(t, runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(lifeCrash{})
		}
	}})
	var dead events
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v", r)
			}
		}()
		_, _ = crashing.Run(deadline(t), runtime.Request{Prompt: strings.Repeat("write it ", 300), Model: gateway.model()}, dead.observe)
	}()
	env := map[string]string{"SOMA_URL": gateway.srv.URL, "SOMA_TOKEN": "fixture-token"}
	rt := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Environment: func(key string) string { return env[key] }})
	id := dead.accepted(t).ConversationID
	handoff, err := rt.SummarizeHandoff(deadline(t), id, "")
	if err != nil {
		t.Fatal(err)
	}
	compaction, err := rt.CompactConversation(deadline(t), id, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, summary := range []string{handoff.Summary, compaction.Summary} {
		if !strings.Contains(summary, "tool=write state=unknown") || !strings.Contains(summary, "verify before retrying") {
			t.Errorf("summary = %q", summary)
		}
	}
}
