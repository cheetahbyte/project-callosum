package runtime_test

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestClientReadProjectSessionOnSourceTurn(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "agent")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done") })
	chat, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "chat message", runtime.AgentRunOptions{ID: "source", Model: gateway.model()})
	if err != nil {
		t.Fatal(err)
	}
	fresh := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
	var running *runtime.ProjectSessionItem
	work, _, err := rt.AssignWork(deadline(t), p.ID, a.ID, "independent assignment", runtime.AgentRunOptions{
		ID: "chat-" + chat.RunID, Model: gateway.model(), Observe: func(e runtime.Event) {
			if e.Kind != runtime.EventAccepted {
				return
			}
			view, readErr := fresh.ReadConversation(t.Context(), chat.ConversationID)
			if readErr != nil || len(view.Turns) != 1 {
				t.Errorf("read while active: %+v, %v", view, readErr)
				return
			}
			running = view.Turns[0].ProjectSession
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if running == nil || running.Outcome != "running" || running.RunID != work.RunID || running.ConversationID != work.ConversationID {
		t.Errorf("active session = %+v, want running for %s / %s", running, work.ConversationID, work.RunID)
	}
	view, err := fresh.ReadConversation(t.Context(), chat.ConversationID[:8])
	if err != nil || len(view.Turns) != 1 {
		t.Fatalf("read conversation: %+v, %v", view, err)
	}
	want := `"project_session":{"conversation_id":"` + work.ConversationID + `","run_id":"` + work.RunID + `","outcome":"completed"}`
	if raw := encode(t, view); !strings.Contains(raw, want) {
		t.Fatalf("missing %s in %s", want, raw)
	}
	workView, err := fresh.ReadConversation(t.Context(), work.ConversationID)
	if err != nil || strings.Contains(encode(t, workView), `"project_session"`) {
		t.Fatalf("assignment should not show a session link: %+v, %v", workView, err)
	}
}

func TestClientReadProjectSessionRejectsAnotherAgentOrCheckout(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "agent")
	other := createAssistant(t, rt, "other")
	addAgent(t, rt, p.ID, a.ID)
	addAgent(t, rt, p.ID, other.ID)
	linked := runtime.New(runtime.Options{DataDir: data, Workspace: t.TempDir()})
	if _, err := linked.AttachToProject(t.Context(), p.ID); err != nil {
		t.Fatal(err)
	}
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done") })
	for _, tc := range []struct {
		id, agent string
		target    *runtime.Runtime
	}{
		{"wrong-agent", other.ID, rt},
		{"wrong-checkout", a.ID, linked},
	} {
		chat, _, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "chat message", runtime.AgentRunOptions{ID: tc.id, Model: gateway.model()})
		if err != nil {
			t.Fatal(err)
		}
		assignWork(t, tc.target, gateway, p.ID, tc.agent, "unrelated work", "chat-"+chat.RunID)
		view, err := rt.ReadConversation(t.Context(), chat.ConversationID)
		if err != nil || strings.Contains(encode(t, view), `"project_session"`) {
			t.Fatalf("%s: unrelated work attributed to chat: %+v, %v", tc.id, view, err)
		}
	}
}
