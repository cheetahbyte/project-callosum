package runtime_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestProjectChatConvergesOnOneConversationWhileAssignmentHoldsWriter(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gate := lifeNewGate()
	work := newScripted(t, func(_ int, req wire.Request) string {
		if !slices.Equal(toolNames(req), rootTools) {
			t.Errorf("assignment tools = %v, want %v", toolNames(req), rootTools)
		}
		gate.hold()
		return answer("work done")
	})
	ctx := deadline(t)
	ended := make(chan error, 1)
	go func() {
		_, _, err := rt.AssignWork(ctx, p.ID, a.ID, "finish the release notes", runtime.AgentRunOptions{Model: work.model()})
		ended <- err
	}()
	defer gate.openGate()
	select {
	case <-gate.entered:
	case err := <-ended:
		t.Fatalf("assignment ended before it held the writer: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	home := t.TempDir()
	settingsWrite(t, filepath.Join(home, ".agents", "skills", "review", "SKILL.md"), "---\nname: review\ndescription: Review\n---\nBUSY_SKILL")
	writeSkill(t, workspace, "release", "Check release notes", "BUSY_SELECTED_SKILL")
	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, UserHome: home})
	if err := client.SetAssistantProfile(ctx, a.ID, runtime.AssistantProfile{Instructions: "BUSY_PROFILE", Skills: []string{"review"}}); err != nil {
		t.Fatal(err)
	}
	chat := done(t)
	_, _, refusalErr := client.ProjectAgentChat(ctx, p.ID, a.ID, "do not send", runtime.AgentRunOptions{Model: chat.model(), Skill: "missing"})
	if ref := lifeRefusal(t, refusalErr, runtime.RefusedSkill); ref.Skill != "missing" || len(chat.requests()) != 0 {
		t.Fatalf("busy chat did not refuse missing selection: %+v", ref)
	}
	var conversation string
	for _, id := range []string{"first-chat", "second-chat"} {
		opt := runtime.AgentRunOptions{Model: chat.model(), ID: id}
		if id == "first-chat" {
			opt.Skill = "release"
		}
		message := "let's talk about the release"
		run, result, err := client.ProjectAgentChat(ctx, p.ID, a.ID, message, opt)
		if err != nil || result.Outcome != inference.OutcomeCompleted || run.ConversationID == "" {
			t.Fatalf("busy chat %s: run %+v, outcome %q, err %v", id, run, result.Outcome, err)
		}
		if conversation != "" && run.ConversationID != conversation {
			t.Fatalf("busy reply went to conversation %s, want %s", run.ConversationID, conversation)
		}
		conversation = run.ConversationID
		rec, err := client.RunRecord(ctx, run.RunID)
		if err != nil || rec.Tools || rec.SideOf != "" {
			t.Fatalf("busy chat was not saved as an ordinary tool-less turn: %+v, %v", rec, err)
		}
		_, _, err = client.ProjectAgentChat(ctx, p.ID, a.ID, message, opt)
		if duplicate := lifeRefusal(t, err, runtime.RefusedDuplicate); duplicate.RunID != run.RunID {
			t.Fatalf("duplicate named run %s, want %s", duplicate.RunID, run.RunID)
		}
	}
	if _, err := client.Run(ctx, runtime.Request{Prompt: "a second writer", Model: chat.model()}, nil); !errors.Is(err, runtime.ErrWorkspaceBusy) {
		t.Fatalf("second writer error = %v, want workspace busy", err)
	}
	if reqs := chat.requests(); len(reqs) != 2 {
		t.Fatalf("got %d requests, want two", len(reqs))
	} else {
		for _, req := range reqs {
			if len(req.Tools) != 0 || !strings.Contains(req.System, "BUSY_PROFILE") || !strings.Contains(req.System, "BUSY_SKILL") {
				t.Fatalf("busy chat should send the profile but no tools: %+v", req)
			}
		}
		if !strings.Contains(reqs[0].System, "<skill name=\"release\" source=\"project\">\nBUSY_SELECTED_SKILL\n</skill>") ||
			strings.Contains(reqs[1].System, "BUSY_SELECTED_SKILL") {
			t.Fatalf("busy chat should send the selected skill only on the naming turn: %q, %q", reqs[0].System, reqs[1].System)
		}
	}

	gate.openGate()
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	run, _, err := client.ProjectAgentChat(ctx, p.ID, a.ID, "the writer is free", runtime.AgentRunOptions{Model: chat.model()})
	if err != nil || run.ConversationID != conversation {
		t.Fatalf("idle chat: %+v, %v; want conversation %s", run, err, conversation)
	}
	// The fixture has skills, so the assistant also gets load_skill (spec 0059).
	if tools := toolNames(chat.requests()[2]); !slices.Equal(tools, append(slices.Clone(rootTools), "start_session", "load_skill")) {
		t.Fatalf("idle chat tools = %v, want normal workspace, start and skill tools", tools)
	}
}
