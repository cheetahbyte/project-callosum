package runtime_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/localtools"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func occupy(t *testing.T, workspace string) (release func()) {
	t.Helper()
	slot, err := localtools.OpenExclusive(workspace)
	if err != nil {
		t.Fatal(err)
	}
	return sync.OnceFunc(func() {
		if err := slot.Close(); err != nil {
			t.Error(err)
		}
	})
}

func TestAgentRunsShareAWorkspace(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case lastText(req) == lifeHold:
			g.hold()
		case strings.Contains(lastText(req), "write beside"):
			return calls(callBlock("w1", "write", `{"path":"beside.txt","content":"shared"}`))
		}
		return answer("done")
	})
	_, ended := lifeComplete(t, rt, runtime.Request{Prompt: "an earlier turn", Model: gateway.model()})
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	run.seen.accepted(t)

	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	for name, req := range map[string]runtime.Request{
		"prompt":       {Prompt: "write beside", Model: gateway.model()},
		"continuation": {Prompt: "go on", Model: gateway.model(), Conversation: ended.ConversationID},
		"ephemeral":    {Prompt: "unsaved", Model: gateway.model(), Ephemeral: true},
	} {
		if res, err := client.Run(deadline(t), req, nil); err != nil || res.Outcome != inference.OutcomeCompleted {
			t.Errorf("%s beside a live run = %+v, %v", name, res, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(workspace, "beside.txt")) //nolint:gosec // G304: a fixture file in the test's workspace
	if err != nil || string(b) != "shared" {
		t.Errorf("file written beside a live run = %q, %v", b, err)
	}
	if done, err := run.finish(t, g); err != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("live run: %+v, %v", done, err)
	}
}

func TestReservedWorkspaceRefusesRunsBeforeRecordingThem(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	gateway := done(t)
	release := occupy(t, workspace)
	defer release()
	req := runtime.Request{Prompt: "work", Model: gateway.model(), RequestID: "reserved-1"}
	var seen events
	if _, err := rt.Run(deadline(t), req, seen.observe); !errors.Is(err, runtime.ErrWorkspaceBusy) || errors.Is(err, runtime.ErrWorkspace) {
		t.Fatalf("run in a reserved workspace = %v", err)
	}
	if list, err := rt.Conversations(t.Context()); err != nil || len(list) != 0 || len(seen.all) != 0 || len(gateway.requests()) != 0 {
		t.Fatalf("the refused run left %+v, %v, events %+v", list, err, seen.all)
	}
	release()
	lifeComplete(t, rt, req)
}

func TestResentRequestIDOfALiveRunIsADuplicate(t *testing.T) {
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
	_, err := client.Run(deadline(t), original, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedDuplicate); refusal.RunID != live.RunID || refusal.Outcome != "completed" {
		t.Errorf("refusal after the run = %+v", refusal)
	}
}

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
