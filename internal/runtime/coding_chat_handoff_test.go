package runtime_test

import (
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestUserContinuesAssistantStartedCodingChatFromSidebar(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls(callBlock("start", "start_work", `{"project":"`+p.ID+`","instructions":"Draft notes","name":"Notes","worktree":true,"branch":"release/notes"}`))
		}
		if lastText(req) == "Add a changelog" {
			return answer("Changelog added")
		}
		return answer("Draft ready")
	})
	main := runtime.New(runtime.Options{DataDir: data})
	if _, err := main.AssistantChat(deadline(t), a.ID, "Prepare release", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	sidebar, err := runtime.New(runtime.Options{DataDir: data, Workspace: dir}).ReadThreads(t.Context())
	if err != nil || len(sidebar.Threads) != 1 {
		t.Fatalf("project sidebar: %+v, %v", sidebar, err)
	}
	thread := sidebar.Threads[0]
	if thread.Title != "Notes" || thread.Workspace == dir {
		t.Fatalf("expected named chat in its own checkout: %+v", thread)
	}
	checkout := runtime.Options{DataDir: data, Workspace: thread.Workspace}
	model := gateway.model()
	model.Upstream, model.Model = "", ""
	if _, err = runtime.New(checkout).Run(deadline(t), runtime.Request{Conversation: thread.ID, Prompt: "Add a changelog", Model: model}, nil); err != nil {
		t.Fatal(err)
	}
	view, err := runtime.New(checkout).ReadConversation(t.Context(), thread.ID)
	if err != nil || len(view.Turns) != 2 || view.Turns[0].Prompt != "Draft notes" || view.Turns[1].Prompt != "Add a changelog" || view.Turns[1].Answer != "Changelog added" {
		t.Fatalf("reopened transcript: %+v, %v", view, err)
	}
}
