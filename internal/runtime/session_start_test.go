package runtime_test

import (
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestProjectChatStartsParallelIsolatedSessionsAndReloadsBoth(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gate := make(chan struct{}, 2)
	both := make(chan struct{})
	var ready sync.Once
	ctx := deadline(t)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		last := lastText(req)
		switch {
		case n == 0:
			return calls(callBlock("one", "start_session", `{"instructions":"isolated-one","worktree":true,"branch":"one","name":"First session"}`), callBlock("two", "start_session", `{"instructions":"isolated-two","worktree":true,"branch":"two","name":"Second session"}`))
		case last == "isolated-one" || last == "isolated-two":
			gate <- struct{}{}
			if len(gate) == 2 {
				ready.Do(func() { close(both) })
			}
			select {
			case <-both:
			case <-ctx.Done():
				t.Error("assignments did not overlap")
			}
			return answer("work result")
		case strings.Contains(last, "Runtime notification"):
			return answer("reported work")
		}
		return answer("launching")
	})
	chat, _, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "start both", runtime.AgentRunOptions{Model: gateway.model()})
	if err != nil {
		t.Fatal(err)
	}
	if len(gate) != 2 {
		t.Fatalf("expected two ordinary coding prompts, saw %d", len(gate))
	}
	fresh := runtime.New(runtime.Options{DataDir: data, Workspace: dir})
	view, err := fresh.ReadConversation(t.Context(), chat.ConversationID)
	if err != nil || len(view.Turns) != 3 || len(view.Turns[0].ProjectSessions) != 2 || !view.Turns[1].ProjectSessionReply || !view.Turns[2].ProjectSessionReply {
		t.Fatalf("reloaded chat = %+v, %v", view, err)
	}
	for _, s := range view.Turns[0].ProjectSessions {
		if s.Outcome != "completed" {
			t.Fatalf("session = %+v", s)
		}
	}
	project := inspectProject(t, fresh, p.ID)
	if len(project.Workspaces) != 3 {
		t.Fatalf("workspaces = %+v", project.Workspaces)
	}
}

func TestAssistantWorkUsesSavedMachineAndNeverFallsBack(t *testing.T) {
	h, data := newPairedHost(t)
	remote := t.TempDir()
	id := h.connectNative(t, "test-machine", remote, nil)
	projectRT := runtime.New(runtime.Options{DataDir: data, Workspace: h.workspace})
	p := createProject(t, projectRT)
	a := createAssistant(t, projectRT, "ada")
	addAgent(t, projectRT, p.ID, a.ID)
	chat := runtime.New(runtime.Options{DataDir: data})
	if err := chat.SetMachinePreference("testing", id+"/"+remoteWorkspace); err != nil {
		t.Fatal(err)
	}
	if err := chat.SetMachinePreference("development", "not-connected/docs"); err != nil {
		t.Fatal(err)
	}
	fresh := runtime.New(runtime.Options{DataDir: data})
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("launch", "start_work", `{"project":"`+p.ID+`","instructions":"write on testing","machine":"testing"}`))
		case 2:
			names := toolNames(req)
			if !slices.Contains(names, "computer_shell") || slices.Contains(names, "shell") || slices.Contains(names, "write") || slices.Contains(names, "delegate") {
				t.Errorf("remote assignment offered %v", names)
			}
			return calls(callBlock("write", "computer_shell", `{"command":"printf 'remote only' > machine.txt"}`))
		}
		return answer("done")
	})
	if _, err := fresh.AssistantChat(deadline(t), a.ID, "use testing", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(remote)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if payload, err := root.ReadFile("machine.txt"); err != nil || string(payload) != "remote only" {
		t.Fatalf("remote file = %q, %v", payload, err)
	}
	other := createAssistant(t, projectRT, "other")
	addAgent(t, projectRT, p.ID, other.ID)
	refused := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("launch", "start_work", `{"project":"`+p.ID+`","instructions":"refuse missing machine","machine":"development"}`))
		}
		return answer("requested")
	})
	if _, err := fresh.AssistantChat(deadline(t), other.ID, "use development", runtime.AgentRunOptions{Model: refused.model()}); err == nil || !strings.Contains(err.Error(), "unavailable") || len(refused.requests()) != 2 {
		t.Fatalf("refusal = %v; requests=%d", err, len(refused.requests()))
	}
}
