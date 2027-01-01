package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

func asideLog(t *testing.T, msgs ...core.Message) *session.Log {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	log := session.Create(t.TempDir(), t.TempDir(), "")
	for i := range msgs {
		if err := log.Append(session.Entry{Kind: session.KindMessage, Message: &msgs[i]}); err != nil {
			t.Fatal(err)
		}
	}
	return log
}

func TestAsideLeavesTheConversationUnchanged(t *testing.T) {
	log := asideLog(t, userMessage("fix the bug"), core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "on it"}}})
	var reqs []core.Request
	a := New(Options{Log: log, Provider: recordProvider{&reqs}})
	answer, _, err := a.Aside(context.Background(), "what is a goroutine?")
	if err != nil || answer != "done" {
		t.Fatalf("Aside = %q, %v", answer, err)
	}
	for _, l := range []*session.Log{log, reopenLog(t, log)} {
		for _, m := range l.Messages() {
			if strings.Contains(m.Text(), "goroutine") || m.Text() == "done" {
				t.Fatalf("side question or answer reached the session: %+v", m)
			}
		}
		if n := len(l.Messages()); n != 2 {
			t.Fatalf("session has %d messages, want 2", n)
		}
	}
}

func TestAsideSendsTheConversationThenTheQuestion(t *testing.T) {
	log := asideLog(t, userMessage("fix the bug"))
	var reqs []core.Request
	a := New(Options{Log: log, Provider: recordProvider{&reqs}, Tools: []core.Tool{countTool{new(int)}}})
	if _, _, err := a.Aside(context.Background(), "what is a goroutine?"); err != nil {
		t.Fatal(err)
	}
	msgs := reqs[0].Messages
	if len(msgs) != 2 || msgs[0].Text() != "fix the bug" || !strings.HasSuffix(msgs[1].Text(), "what is a goroutine?") {
		t.Fatalf("request messages = %+v", msgs)
	}
	if len(reqs[0].Tools) != 1 || reqs[0].SessionID != log.ID() || log.ID() == "" {
		t.Fatalf("request tools = %d, session id = %q; want the main request's tools and session %q", len(reqs[0].Tools), reqs[0].SessionID, log.ID())
	}
}

func TestAsideRunsNoToolTheModelCalls(t *testing.T) {
	log := asideLog(t, userMessage("hi"))
	runs := 0
	p := scriptedAside{core.Message{Blocks: []core.Block{
		{Type: core.BlockText, Text: "answer"},
		{Type: core.BlockToolCall, CallID: "c1", Name: "t", Args: json.RawMessage(`{}`)},
	}}}
	a := New(Options{Log: log, Provider: p, Tools: []core.Tool{countTool{&runs}}})
	answer, _, err := a.Aside(context.Background(), "q")
	if err != nil || answer != "answer" || runs != 0 {
		t.Fatalf("Aside = %q, %v; tool ran %d times", answer, err, runs)
	}
}

func TestAsideWithoutAnswerIsAnError(t *testing.T) {
	log := asideLog(t, userMessage("hi"))
	a := New(Options{Log: log, Provider: scriptedAside{core.Message{}}})
	if _, _, err := a.Aside(context.Background(), "q"); err == nil {
		t.Fatal("Aside returned no error for an empty reply")
	}
}

func TestAsideToAConversationHoldingProviderIsAToolLessRequestOutsideTheSession(t *testing.T) {
	call := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "c1", Name: "t", Args: json.RawMessage(`{}`)}}}
	log := asideLog(t, userMessage("fix the bug"), call)
	use := core.Usage{Input: 12, Output: 3, Cost: 0.5}
	p := &holdingProvider{reply: core.Message{Blocks: []core.Block{{Type: core.BlockText, Text: "a goroutine is a thread"}}, Usage: &use}}
	runs := 0
	a := New(Options{Log: log, Provider: p, Tools: []core.Tool{countTool{&runs}}})
	answer, usage, err := a.Aside(context.Background(), "what is a goroutine?")
	if err != nil || answer != "a goroutine is a thread" || usage != use {
		t.Fatalf("Aside = %q, %+v, %v", answer, usage, err)
	}
	if len(p.reqs) != 1 {
		t.Fatalf("provider got %d requests, want 1", len(p.reqs))
	}
	req := p.reqs[0]
	if len(req.Tools) != 0 || req.SessionID != "" {
		t.Fatalf("request tools = %d, session id = %q; want none and empty", len(req.Tools), req.SessionID)
	}
	if len(req.Messages) != 2 || req.Messages[0].Text() != "fix the bug" || !strings.HasSuffix(req.Messages[1].Text(), "what is a goroutine?") {
		t.Fatalf("request messages = %+v", req.Messages)
	}
	if n := len(log.Messages()); n != 2 || log.Usage() != use || runs != 0 {
		t.Fatalf("session has %d messages and usage %+v, tool ran %d times; want 2, %+v, 0", n, log.Usage(), runs, use)
	}
}

func TestAsideReturnsTheReplyUsageEvenWithoutAnAnswer(t *testing.T) {
	log := asideLog(t, userMessage("hi"))
	use := core.Usage{Input: 4, Output: 1}
	a := New(Options{Log: log, Provider: scriptedAside{core.Message{Usage: &use}}})
	_, usage, err := a.Aside(context.Background(), "q")
	if err == nil || usage != use || log.Usage() != use {
		t.Fatalf("Aside usage = %+v, log usage = %+v, err = %v", usage, log.Usage(), err)
	}
}

func TestAsideMessagesDropAToolCallStillRunning(t *testing.T) {
	call := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
		{Type: core.BlockToolCall, CallID: "c1", Name: "t"},
		{Type: core.BlockToolCall, CallID: "c2", Name: "t"},
	}}
	done := core.Message{Role: core.RoleTool, CallID: "c1"}
	got := asideMessages([]core.Message{userMessage("hi"), call, done}, "q")
	if len(got) != 2 || got[0].Text() != "hi" || got[1].Role != core.RoleUser {
		t.Fatalf("asideMessages = %+v", got)
	}
}

func TestAsideMessagesKeepAnsweredToolCalls(t *testing.T) {
	call := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "c1", Name: "t"}}}
	done := core.Message{Role: core.RoleTool, CallID: "c1"}
	if got := asideMessages([]core.Message{userMessage("hi"), call, done}, "q"); len(got) != 4 {
		t.Fatalf("asideMessages kept %d messages, want 4", len(got))
	}
}

type scriptedAside struct{ reply core.Message }

func (p scriptedAside) Stream(context.Context, core.Request, func(core.Delta)) (core.Message, error) {
	return p.reply, nil
}

// holdingProvider keeps the conversation itself, like Claude Code, and
// records every request.
type holdingProvider struct {
	reply core.Message
	reqs  []core.Request
}

func (p *holdingProvider) Stream(_ context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	p.reqs = append(p.reqs, req)
	return p.reply, nil
}

func (*holdingProvider) HoldsConversation() bool { return true }
