package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantChatNewTranscriptIsEmptyWithoutWorkspace(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	standalone := runtime.New(runtime.Options{DataDir: data})
	view, err := standalone.ReadAssistantChat(t.Context(), a.ID)
	if err != nil || view.Version != runtime.ReadVersion || view.ID != "" || view.Turns == nil || len(view.Turns) != 0 {
		t.Fatalf("new chat: %+v, %v", view, err)
	}
}

func TestAssistantChatPersistsMemoryAndPrivateWorkspace(t *testing.T) {
	rt, checkout, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bert")
	remember(t, rt, a.ID, "old-ada-memory")
	remember(t, rt, b.ID, "bert-only-memory")
	assign(t, rt, a.ID, "responsibility-outside-chat")
	home := t.TempDir()
	for _, dir := range []string{checkout, home} {
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("not-chat-guidance"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("w", "write", `{"path":"chat.txt","content":"ada artifact"}`))
		}
		return answer("reply " + strconv.Itoa(n))
	})
	caller := runtime.New(runtime.Options{DataDir: data, Workspace: checkout, UserHome: home})
	var seen events
	first := runtime.AgentRunOptions{ID: "first", Model: gateway.model(), Observe: seen.observe}
	if result, err := caller.AssistantChat(deadline(t), a.ID, "first message", first); err != nil || result.FinalReply != "reply 1" {
		t.Fatalf("first chat: %+v, %v", result, err)
	}
	accepted := seen.accepted(t)
	if len(seen.of(runtime.EventProgress)) == 0 {
		t.Fatal("no turn progress")
	}
	read, readErr := caller.RunRecord(t.Context(), accepted.RunID)
	if readErr != nil || read.Workspace == checkout || read.Workspace == home {
		t.Fatalf("run workspace = %q, %v", read.Workspace, readErr)
	}
	if mode, err := os.Stat(read.Workspace); err != nil || mode.Mode().Perm() != 0o700 {
		t.Fatalf("private workspace = %v, %v", mode, err)
	}
	if artifact, err := os.ReadFile(filepath.Join(read.Workspace, "chat.txt")); err != nil || string(artifact) != "ada artifact" {
		t.Fatalf("workspace artifact: %q, %v", artifact, err)
	}
	for _, dir := range []string{checkout, home} {
		if _, err := os.Stat(filepath.Join(dir, "chat.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("artifact in %q: %v", dir, err)
		}
	}
	setMemory(t, rt, a.ID, "new-ada-memory")
	restarted := runtime.New(runtime.Options{DataDir: data})
	if _, err := restarted.AssistantChat(deadline(t), a.ID, "first message", first); err == nil {
		t.Fatal("a retry of the first turn was accepted")
	} else if refusal, ok := errors.AsType[*runtime.RefusalError](err); !ok || refusal.Reason != runtime.RefusedDuplicate || refusal.RunID != accepted.RunID {
		t.Fatalf("first turn retry: %v", err)
	}
	second := runtime.AgentRunOptions{ID: "second", Model: gateway.model(), ExpectedRunID: accepted.RunID}
	if _, err := restarted.AssistantChat(deadline(t), a.ID, "second message", second); err != nil {
		t.Fatal(err)
	}
	var other events
	if _, err := restarted.AssistantChat(deadline(t), b.ID, "bert message", runtime.AgentRunOptions{Model: gateway.model(), Observe: other.observe}); err != nil {
		t.Fatal(err)
	}
	otherRun, err := caller.RunRecord(t.Context(), other.accepted(t).RunID)
	if err != nil || otherRun.Workspace == read.Workspace || otherRun.ConversationID == accepted.ConversationID {
		t.Fatalf("other assistant run = %+v, %v", otherRun, err)
	}
	reqs := gateway.requests()
	if len(reqs) != 4 {
		t.Fatalf("requests = %d, want 4", len(reqs))
	}
	for i, tc := range []struct {
		req            wire.Request
		want, excluded []string
	}{
		{reqs[0], []string{a.ID, "old-ada-memory", "first message"}, []string{"bert-only-memory", "responsibility-outside-chat"}},
		{reqs[2], []string{"first message", "reply 1", "new-ada-memory", "second message"}, []string{"old-ada-memory", "bert-only-memory", "responsibility-outside-chat"}},
		{reqs[3], []string{b.ID, "bert-only-memory", "bert message"}, []string{"first message", "new-ada-memory"}},
	} {
		payload := encode(t, tc.req)
		for _, want := range tc.want {
			if !strings.Contains(payload, want) {
				t.Errorf("request %d missing %q", i, want)
			}
		}
		for _, bad := range append(tc.excluded, "not-chat-guidance", "start_session") {
			if strings.Contains(payload, bad) {
				t.Errorf("request %d contains %q", i, bad)
			}
		}
	}
	view, err := restarted.ReadAssistantChat(t.Context(), a.ID)
	if err != nil || view.ID != accepted.ConversationID || len(view.Turns) != 2 || view.Turns[0].Prompt != "first message" || view.Turns[1].Prompt != "second message" || view.Turns[1].Answer != "reply 2" {
		t.Fatalf("reopened transcript: %+v, %v", view, err)
	}
	if run, err := caller.RunRecord(t.Context(), view.Turns[0].RunID); err != nil || !run.Retained {
		t.Fatalf("assistant chat run retained = %v, %v", run.Retained, err)
	}
	if list, err := caller.ReadConversations(t.Context()); err != nil || len(list.Conversations) != 0 {
		t.Fatalf("caller workspace conversations: %+v, %v", list, err)
	}
}

func TestAssistantChatCancelAndArchiveRefusal(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	other := reopen(data, t.TempDir())
	gateway := done(t)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	var active string
	result, err := rt.AssistantChat(ctx, a.ID, "stop this turn", runtime.AgentRunOptions{
		Model: gateway.model(), Observe: func(e runtime.Event) {
			if e.Kind != runtime.EventAccepted {
				return
			}
			active = e.Accepted.ConversationID
			if v, err := other.ReadAssistantChat(t.Context(), a.ID); err != nil || v.ID != active || len(v.Turns) != 1 || v.Turns[0].Outcome != runtime.OutcomeUnfinished {
				t.Errorf("live read: %+v, %v", v, err)
			}
			if _, err := other.RemoveAssistant(t.Context(), a.Name); !errors.Is(err, runtime.ErrAssistantInUse) {
				t.Errorf("archive during chat: %v", err)
			}
			if _, err := other.AssistantChat(ctx, a.ID, "competing turn", runtime.AgentRunOptions{Model: gateway.model()}); err == nil {
				t.Error("competing turn accepted")
			} else if refusal, ok := errors.AsType[*runtime.RefusalError](err); !ok || refusal.Reason != runtime.RefusedConversationLive {
				t.Errorf("competing turn: %v", err)
			}
			cancel()
		},
	})
	if err != nil || result.Outcome != inference.OutcomeCancelled || len(gateway.requests()) != 0 {
		t.Fatalf("cancelled turn: %+v, %v, requests=%d", result, err, len(gateway.requests()))
	}
	view, err := other.ReadAssistantChat(t.Context(), a.ID)
	if err != nil || view.ID != active || len(view.Turns) != 1 || view.Turns[0].Outcome != "cancelled" {
		t.Fatalf("saved cancelled turn: %+v, %v", view, err)
	}
	if _, err := other.RemoveAssistant(t.Context(), a.Name); err != nil {
		t.Fatal(err)
	}
	if _, err := other.ReadAssistantChat(t.Context(), a.ID); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("archived chat read: %v", err)
	}
	if _, err := other.AssistantChat(deadline(t), a.ID, "archived message", runtime.AgentRunOptions{Model: gateway.model()}); !errors.Is(err, runtime.ErrAssistantArchived) || len(gateway.requests()) != 0 {
		t.Fatalf("archived chat turn: %v, requests=%d", err, len(gateway.requests()))
	}
}

func TestAssistantChatPersistsFailureAndRecoversInterruptedTurn(t *testing.T) {
	crashed, _, data := host(t, runtime.Seams{Barrier: func(stage string) {
		if stage == "after-intent" {
			panic(lifeCrash{})
		}
	}})
	a := createAssistant(t, crashed, "ada")
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("l", "list", `{"path":"."}`))
		case 1:
			return "error:model unavailable"
		default:
			return answer("back again")
		}
	})
	var dead events
	func() {
		defer func() {
			if got := recover(); got != (lifeCrash{}) {
				t.Fatalf("crash seam: %v", got)
			}
		}()
		_, _ = crashed.AssistantChat(deadline(t), a.ID, "interrupted turn", runtime.AgentRunOptions{Model: gateway.model(), Observe: dead.observe})
	}()
	accepted := dead.accepted(t)
	if len(gateway.requests()) != 1 {
		t.Fatal("crash dispatched another model request")
	}
	restarted := runtime.New(runtime.Options{DataDir: data})
	var next events
	result, turnErr := restarted.AssistantChat(deadline(t), a.ID, "failing turn", runtime.AgentRunOptions{Model: gateway.model(), Observe: next.observe})
	if turnErr != nil || result.Outcome != inference.OutcomeFailed {
		t.Fatalf("failed turn: %+v, %v", result, turnErr)
	}
	if recovered := next.of(runtime.EventRecovered); len(recovered) != 1 || recovered[0].RunID != accepted.RunID || recovered[0].Recovery.Disposition != "interrupted" {
		t.Fatalf("recovery events: %+v", recovered)
	}
	if result, err := restarted.AssistantChat(deadline(t), a.ID, "next turn", runtime.AgentRunOptions{Model: gateway.model()}); err != nil || result.FinalReply != "back again" {
		t.Fatalf("turn after failure: %+v, %v", result, err)
	}
	view, err := restarted.ReadAssistantChat(t.Context(), a.ID)
	if err != nil || view.ID != accepted.ConversationID || len(view.Turns) != 3 || view.Turns[0].Outcome != "interrupted" || view.Turns[1].Outcome != "failed" || view.Turns[2].Outcome != "completed" || len(gateway.requests()) != 3 {
		t.Fatalf("recovered transcript: %+v, %v, requests=%d", view, err, len(gateway.requests()))
	}
}

func TestAssistantChatRefusesSymlinkedWorkspace(t *testing.T) {
	rt, checkout, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	chats := filepath.Join(data, "assistant-chats")
	if err := os.RemoveAll(filepath.Join(chats, a.ID)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(checkout, filepath.Join(chats, a.ID)); err != nil {
		t.Fatal(err)
	}
	gateway := done(t)
	if _, err := rt.AssistantChat(deadline(t), a.ID, "message", runtime.AgentRunOptions{Model: gateway.model()}); !errors.Is(err, runtime.ErrWorkspace) || len(gateway.requests()) != 0 {
		t.Fatalf("symlinked chat workspace: %v, requests=%d", err, len(gateway.requests()))
	}
	if view, err := rt.ReadAssistantChat(t.Context(), a.ID); err != nil || view.ID != "" {
		t.Fatalf("refusal created a chat: %+v, %v", view, err)
	}
}

func TestAssistantChatRefusesArchiveBetweenPreparationAndAcceptance(t *testing.T) {
	var archive func()
	rt, checkout, data := host(t, runtime.Seams{Barrier: func(stage string) {
		if stage == "before-input" {
			archive()
		}
	}})
	a := createAssistant(t, rt, "ada")
	archive = func() {
		if _, err := reopen(data, checkout).RemoveAssistant(t.Context(), a.Name); err != nil {
			t.Fatal(err)
		}
	}
	gateway := done(t)
	var seen events
	if _, err := rt.AssistantChat(deadline(t), a.ID, "prepared turn", runtime.AgentRunOptions{Model: gateway.model(), Observe: seen.observe}); !errors.Is(err, runtime.ErrAssistantArchived) || len(seen.of(runtime.EventAccepted)) != 0 || len(gateway.requests()) != 0 {
		t.Fatalf("admission after archive: %v, requests=%d", err, len(gateway.requests()))
	}
}

func TestAssistantChatProposesAvatarWithoutChangingIt(t *testing.T) {
	rt, checkout, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	proposal := "```avatar\n{\"shape\":\"mug\",\"material\":\"glass\",\"color\":\"#123abc\"}\n```"
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if !strings.Contains(req.System, "```avatar") || !strings.Contains(req.System, "watering-can") {
			t.Error("missing avatar proposal guidance")
		}
		return answer(proposal)
	})
	_, err := rt.AssistantChat(deadline(t), a.ID, "Design your avatar", runtime.AgentRunOptions{Model: gateway.model()})
	if err != nil {
		t.Fatal(err)
	}
	reopened := runtime.New(runtime.Options{DataDir: data, Workspace: checkout})
	view, err := reopened.ReadAssistantChat(t.Context(), a.ID)
	if err != nil || len(view.Turns) != 1 || view.Turns[0].Answer != proposal {
		t.Fatalf("read proposal: %+v, %v", view, err)
	}
	list, err := reopened.ReadAssistants(t.Context())
	if err != nil || len(list.Assistants) != 1 || list.Assistants[0].Avatar.Chosen {
		t.Fatalf("proposal changed assistant: %+v, %v", list, err)
	}
}

func TestAssistantChatPreflightsCustomAvatarBeforeProposing(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	const definition = `{"name":"Nimbus","body":{"path":"M20 60 Q6 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}`
	args, err := json.Marshal(map[string]string{"definition": definition})
	if err != nil {
		t.Fatal(err)
	}
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			if !slices.Contains(toolNames(req), "validate_avatar") {
				t.Error("main chat doesn't offer avatar preflight")
				return answer("unavailable")
			}
			return calls(callBlock("bad", "validate_avatar", `{"definition":"{}"}`))
		}
		if n == 1 {
			if strings.Contains(allText(req), "Avatar preflight passed") {
				t.Error("empty proposal passed preflight")
			}
			return calls(callBlock("check", "validate_avatar", string(args)))
		}
		if !strings.Contains(allText(req), "Avatar preflight passed") {
			t.Error("missing preflight confirmation")
		}
		return answer("```avatar\n" + definition + "\n```")
	})
	result, err := rt.AssistantChat(deadline(t), a.ID, "Design a cloud", runtime.AgentRunOptions{Model: gateway.model()})
	if err != nil || !strings.Contains(result.FinalReply, definition) {
		t.Fatalf("reply: %q, %v", result.FinalReply, err)
	}
	if len(gateway.requests()) != 3 {
		t.Error("expected refusal, correction, and final proposal")
	}
	list, err := rt.ReadAssistants(t.Context())
	if err != nil || len(list.Assistants) != 1 || list.Assistants[0].Avatar.Chosen {
		t.Fatal("preflight must not apply an avatar")
	}
}

func TestAssistantChatPreflightsUnmodifiedV2Bear(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	bear, err := os.ReadFile("../../testdata/avatar/bear.json")
	if err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]string{"definition": string(bear)})
	if err != nil {
		t.Fatal(err)
	}
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls(callBlock("bear", "validate_avatar", string(args)))
		}
		if !strings.Contains(allText(req), "Avatar preflight passed") {
			t.Error("the unchanged v2 bear did not pass validate_avatar")
		}
		return answer("```avatar\n" + string(bear) + "```")
	})
	result, err := rt.AssistantChat(deadline(t), a.ID, "Check this bear unchanged", runtime.AgentRunOptions{Model: gateway.model()})
	if err != nil || len(gateway.requests()) != 2 || !strings.Contains(result.FinalReply, string(bear)) {
		t.Fatalf("bear proposal: %v", err)
	}
	view, err := rt.ReadAssistant(t.Context(), "ada")
	if err != nil || view.Assistant.Avatar.Chosen {
		t.Fatalf("preflight must not apply the avatar: %v", err)
	}
}

func TestAvatarToolsStayOutOfOrdinaryCodingTurns(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if slices.Contains(toolNames(req), "validate_avatar") || strings.Contains(req.System, "```avatar") {
			t.Error("avatar design leaked into a coding turn")
		}
		return answer("done")
	})
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "ordinary turn", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
}
