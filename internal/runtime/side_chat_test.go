package runtime_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func sideChatRequest(t *testing.T, gateway *scripted, prompt string) wire.Request {
	t.Helper()
	for _, r := range gateway.requests() {
		if strings.HasSuffix(lastText(r), prompt) {
			return r
		}
	}
	t.Fatalf("no request for %q", prompt)
	return wire.Request{}
}

func TestSideChatContinuesWithItsSnapshotWhileTheParentWorks(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	if err := os.WriteFile(filepath.Join(workspace, "AGENTS.md"), []byte("guidance\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	parent := run.seen.accepted(t)
	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})

	_, opened := lifeComplete(t, client, runtime.Request{Prompt: "side one", Model: gateway.model(), Conversation: parent.ConversationID, FollowUpDuring: parent.RunID})
	turns, err := client.Turns(t.Context(), opened.ConversationID)
	if err != nil || len(turns) != 1 || turns[0].Snapshot == "" {
		t.Fatalf("opened side chat = %+v, %v", turns, err)
	}
	snapshot := turns[0].Snapshot
	if _, err = client.Steer(t.Context(), parent.RunID, "newer parent progress", "steer-parent"); err != nil {
		t.Fatal(err)
	}

	var seen events
	second := runtime.Request{Prompt: "side two", Model: gateway.model(), Conversation: opened.ConversationID, NextTurn: true, ExpectedRunID: opened.RunID, RequestID: "side-two"}
	res, err := client.Run(deadline(t), second, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("side continuation = %+v, %v", res, err)
	}
	next := seen.accepted(t)
	if next.ConversationID != opened.ConversationID || next.FollowsRunID != opened.RunID || next.SideOf != parent.RunID || next.SideKind != runtime.SideFollowUp {
		t.Errorf("side continuation accepted = %+v", next)
	}
	lifeWantTextOnly(t, gateway, client, res.RunID, "side two", &seen)
	sent := sideChatRequest(t, gateway, "side two")
	for _, want := range []string{snapshot, "side one"} {
		if !lifeContains(sent, want) {
			t.Errorf("side continuation lacks %q", want)
		}
	}
	if lifeContains(sent, "newer parent progress") {
		t.Error("side continuation contains newer parent progress")
	}
	first, err := client.RunRecord(t.Context(), opened.RunID)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := client.RunRecord(t.Context(), next.RunID)
	if err != nil || latest.AgentID != first.AgentID || latest.SideOf != parent.RunID || latest.SnapshotBytes != 0 {
		t.Errorf("side continuation record = %+v, %v", latest, err)
	}

	count := len(gateway.requests())
	_, err = client.Run(deadline(t), second, nil)
	if dup := lifeRefusal(t, err, runtime.RefusedDuplicate); dup.RunID != next.RunID {
		t.Errorf("resend = %+v, want run %s", dup, next.RunID)
	}
	if got := len(gateway.requests()); got != count {
		t.Errorf("resend sent %d requests", got-count)
	}

	if done, doneErr := run.finish(t, g); doneErr != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("parent = %+v, %v", done, doneErr)
	}
	lifeComplete(t, rt, runtime.Request{Prompt: "parent next", Model: gateway.model(), Conversation: parent.ConversationID, NextTurn: true})
	for _, r := range gateway.requests() {
		if !strings.Contains(lastText(r), "side ") && (lifeContains(r, "side one") || lifeContains(r, "side two")) {
			t.Error("a parent request contains the side chat")
		}
	}

	reloaded := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	parentTurns, err := reloaded.Turns(t.Context(), parent.ConversationID)
	if err != nil || len(parentTurns) != 2 || parentTurns[0].RunID != parent.RunID {
		t.Fatalf("parent after reload = %+v, %v", parentTurns, err)
	}
	threads, err := reloaded.ReadThreads(t.Context())
	if err != nil || len(threads.Threads) != 2 {
		t.Fatalf("threads after reload = %+v, %v", threads, err)
	}
	for _, thread := range threads.Threads {
		if want := map[string]string{opened.ConversationID: parent.ConversationID}[thread.ID]; thread.SideOf != want {
			t.Errorf("thread %s is a side chat of %q, want %q", thread.ID, thread.SideOf, want)
		}
	}
	var lateSeen events
	late, err := reloaded.Run(deadline(t), runtime.Request{Prompt: "side three", Model: gateway.model(), Conversation: opened.ConversationID}, lateSeen.observe)
	if err != nil || late.Outcome != inference.OutcomeCompleted {
		t.Fatalf("side turn after reload = %+v, %v", late, err)
	}
	lifeWantTextOnly(t, gateway, reloaded, late.RunID, "side three", &lateSeen)
	if sent = sideChatRequest(t, gateway, "side three"); !lifeContains(sent, snapshot) || !lifeContains(sent, "side two") || lifeContains(sent, "parent next") {
		t.Error("side turn after the parent ended does not hold exactly its own context")
	}
	if turns, err = reloaded.Turns(t.Context(), opened.ConversationID); err != nil || len(turns) != 3 || turns[0].Snapshot != snapshot {
		t.Errorf("side chat after reload = %d turns, %v", len(turns), err)
	}
}

func TestSideChatContinuationRefusesAgentOptions(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	parent := run.seen.accepted(t)
	_, side := lifeComplete(t, rt, runtime.Request{Prompt: "side", Model: gateway.model(), Conversation: parent.ConversationID, FollowUpDuring: parent.RunID})
	if _, err := run.finish(t, g); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(file, []byte("note"), 0o600); err != nil {
		t.Fatal(err)
	}
	sent := len(gateway.requests())
	base := runtime.Request{Prompt: "again", Model: gateway.model(), Conversation: side.ConversationID, NextTurn: true}
	for name, change := range map[string]func(*runtime.Request){
		"budget":     func(r *runtime.Request) { r.Model = withBudget(r.Model) },
		"retention":  func(r *runtime.Request) { r.Retain = true },
		"skill":      func(r *runtime.Request) { r.Skills = []string{"tidy"} },
		"attachment": func(r *runtime.Request) { r.Attachments = []string{file} },
		"machine":    func(r *runtime.Request) { r.Machine = "local" },
		"computer":   func(r *runtime.Request) { r.Computer, r.ComputerWorkspace = "c1", "docs" },
		"mcp":        func(r *runtime.Request) { r.MCPServerFile = "/missing/server.toml" },
	} {
		t.Run(name, func(t *testing.T) {
			req := base
			change(&req)
			_, err := rt.Run(deadline(t), req, nil)
			lifeInputError(t, err, "side_chat")
		})
	}
	if got := len(gateway.requests()); got != sent {
		t.Errorf("refusals sent %d requests", got-sent)
	}
	turns, err := rt.Turns(t.Context(), side.ConversationID)
	if err != nil || len(turns) != 1 {
		t.Errorf("refusals recorded turns: %d, %v", len(turns), err)
	}
}

func TestCancellingASideChatTurnLeavesTheParentWorking(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	parentGate, sideGate := lifeNewGate(), lifeNewGate()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case lastText(req) == lifeHold:
			parentGate.hold()
			return answer("held done")
		case strings.HasSuffix(lastText(req), "hold side"):
			sideGate.hold()
		}
		return answer("side answer")
	})
	parentRun := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, parentGate)
	parent := parentRun.seen.accepted(t)
	_, side := lifeComplete(t, rt, runtime.Request{Prompt: "side", Model: gateway.model(), Conversation: parent.ConversationID, FollowUpDuring: parent.RunID})

	ctx, cancel := runtime.RunContext(deadline(t), 0)
	defer cancel()
	t.Cleanup(sideGate.openGate)
	go func() {
		select {
		case <-sideGate.entered:
			cancel()
		case <-ctx.Done():
		}
	}()
	res, err := rt.Run(ctx, runtime.Request{Prompt: "hold side", Model: gateway.model(), Conversation: side.ConversationID, NextTurn: true}, nil)
	if err != nil || res.Outcome != inference.OutcomeCancelled {
		t.Fatalf("cancelled side turn = %+v, %v", res, err)
	}
	rec, err := rt.RunRecord(t.Context(), parent.RunID)
	if err != nil || !rec.Live || rec.CancelAccepted {
		t.Errorf("parent after side cancellation = live %v cancelled %v, %v", rec.Live, rec.CancelAccepted, err)
	}
	if done, doneErr := parentRun.finish(t, parentGate); doneErr != nil || done.Outcome != inference.OutcomeCompleted || done.Text != "held done" {
		t.Errorf("parent = %+v, %v", done, doneErr)
	}
}
