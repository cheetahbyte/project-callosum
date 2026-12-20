package runtime_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// While an agent run works in a workspace, a second agent run there, from
// another runtime as another process would host it, is refused before
// anything is recorded or sent, whatever starts it. A side question and a
// follow-up to the live run are text-only and still work. Once the live run
// ended, the refused request ID starts its run as if it was never sent.
func TestBusyWorkspaceRefusesASecondAgentRunOnly(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	_, ended := lifeComplete(t, rt, runtime.Request{Prompt: "an earlier turn", Model: gateway.model()})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	live := run.seen.accepted(t)
	if names := toolNames(gateway.requests()[1]); !slices.Equal(names, rootTools) {
		t.Fatalf("the live run offered %v, want an agent run", names)
	}

	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	sent := len(gateway.requests())
	refused := runtime.Request{Prompt: "a second agent", Model: gateway.model(), RequestID: "busy-request-1"}
	for name, req := range map[string]runtime.Request{
		"prompt":       refused,
		"continuation": {Prompt: "go on", Model: gateway.model(), Conversation: ended.ConversationID},
		"ephemeral":    {Prompt: "unsaved", Model: gateway.model(), Ephemeral: true},
	} {
		var seen events
		_, err := client.Run(deadline(t), req, seen.observe)
		if !errors.Is(err, runtime.ErrWorkspaceBusy) || errors.Is(err, runtime.ErrWorkspace) {
			t.Errorf("%s: error = %v, want %v", name, err, runtime.ErrWorkspaceBusy)
		}
		if len(seen.all) != 0 {
			t.Errorf("%s: events %+v, want none", name, seen.all)
		}
	}
	if got := len(gateway.requests()); got != sent {
		t.Errorf("requests after refusals = %d, want %d", got, sent)
	}
	list, err := client.Conversations(t.Context())
	if err != nil || len(list) != 2 {
		t.Errorf("conversations = %+v, %v; want only the ended and the live one", list, err)
	}
	if turns, err := client.Turns(t.Context(), ended.ConversationID); err != nil || len(turns) != 1 {
		t.Errorf("ended conversation turns = %d, %v; want 1", len(turns), err)
	}

	// Text-only interactions need no writer slot.
	if res, side := lifeComplete(t, client, runtime.Request{Prompt: "a side question", Model: gateway.model(), AskDuring: live.RunID}); side.SideKind != runtime.SideQuestion || res.Text != "answer to a side question" {
		t.Errorf("side question: %+v, %+v", side, res)
	}
	if _, follow := lifeComplete(t, client, runtime.Request{Prompt: "a follow-up", Model: gateway.model(), Conversation: live.ConversationID}); follow.SideKind != runtime.SideFollowUp {
		t.Errorf("follow-up: %+v", follow)
	}
	for _, r := range gateway.requests()[sent:] {
		if len(r.Tools) != 0 {
			t.Errorf("a text-only request offered %v", toolNames(r))
		}
	}

	if done, err := run.finish(t, g); err != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("live run: %+v, %v", done, err)
	}
	res, accepted := lifeComplete(t, client, refused)
	if accepted.RunID != res.RunID || res.Text != "answer to a second agent" {
		t.Errorf("resent request after the refusal: %+v, %+v", accepted, res)
	}
	if rec, err := client.RunRecord(t.Context(), res.RunID); err != nil || !rec.Tools || rec.ClientRequest != "busy-request-1" {
		t.Errorf("resent run record: tools %v request %q, %v", rec.Tools, rec.ClientRequest, err)
	}
}

// A client that resends the request ID of the run holding the workspace,
// after losing its response, is told which run owns that ID, not that the
// workspace is busy; a new request ID is still refused as busy. Neither
// records or sends anything.
func TestBusyWorkspaceRefusesAResentRequestIDAsDuplicate(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	original := runtime.Request{Prompt: lifeHold, Model: gateway.model(), RequestID: "held-request-1"}
	run := lifeStart(t, rt, original, g)
	live := run.seen.accepted(t)

	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	sent := len(gateway.requests())
	var seen events
	_, resent := client.Run(deadline(t), original, seen.observe)
	refusal := lifeRefusal(t, resent, runtime.RefusedDuplicate)
	if refusal.RunID != live.RunID || refusal.ConversationID != live.ConversationID || refusal.Outcome != "unfinished" {
		t.Errorf("refusal = %+v, want run %s of %s unfinished", refusal, live.RunID, live.ConversationID)
	}
	if errors.Is(resent, runtime.ErrWorkspaceBusy) {
		t.Errorf("a duplicate was reported as busy: %v", resent)
	}
	for name, req := range map[string]runtime.Request{
		"new request ID":   {Prompt: lifeHold, Model: gateway.model(), RequestID: "held-request-2"},
		"blank request ID": {Prompt: lifeHold, Model: gateway.model()},
	} {
		if _, err := client.Run(deadline(t), req, seen.observe); !errors.Is(err, runtime.ErrWorkspaceBusy) {
			t.Errorf("%s: error = %v, want %v", name, err, runtime.ErrWorkspaceBusy)
		}
	}
	if len(seen.all) != 0 {
		t.Errorf("events %+v, want none", seen.all)
	}
	if got := len(gateway.requests()); got != sent {
		t.Errorf("requests after refusals = %d, want %d", got, sent)
	}
	if list, err := client.Conversations(t.Context()); err != nil || len(list) != 1 {
		t.Errorf("conversations = %+v, %v; want only the live one", list, err)
	}
	if turns, err := client.Turns(t.Context(), live.ConversationID); err != nil || len(turns) != 1 {
		t.Errorf("live conversation turns = %d, %v; want 1", len(turns), err)
	}
	if done, err := run.finish(t, g); err != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("live run: %+v, %v", done, err)
	}
	// With the workspace free, the resend is refused by admission, as
	// TestLifeResentRequestIDIsRefusedAsDuplicate covers in full.
	_, err := client.Run(deadline(t), original, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedDuplicate); refusal.RunID != live.RunID || refusal.Outcome != "completed" {
		t.Errorf("refusal after the run = %+v", refusal)
	}
}

// A continuation of an ended conversation and a handoff are agent runs with
// every tool, like a new prompt; nothing of an earlier run decides that.
func TestContinuationAndHandoffAreAgentRuns(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(_ int, req wire.Request) string { return answer("answer to " + lastText(req)) })
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "first", Model: gateway.model()})
	next, cont := lifeComplete(t, rt, runtime.Request{Prompt: "continue", Model: gateway.model(), Conversation: first.ConversationID})
	if cont.ConversationID != first.ConversationID || cont.FollowsRunID != first.RunID {
		t.Errorf("continuation accepted %+v", cont)
	}
	handed, handoff := lifeComplete(t, rt, runtime.Request{Prompt: "hand off", Model: gateway.model(), HandoffOf: first.ConversationID})
	if handoff.HandoffOf != first.ConversationID {
		t.Errorf("handoff accepted %+v", handoff)
	}
	reqs := gateway.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	for i, r := range reqs {
		if names := toolNames(r); !slices.Equal(names, rootTools) {
			t.Errorf("request %d offered %v, want %v", i+1, names, rootTools)
		}
	}
	for _, id := range []string{next.RunID, handed.RunID} {
		if rec, err := rt.RunRecord(t.Context(), id); err != nil || !rec.Tools || rec.LegacyGrant != nil {
			t.Errorf("run %s: tools %v legacy grant %+v, %v", id, rec.Tools, rec.LegacyGrant, err)
		}
	}
}
