package runtime_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantCodingSessionCanDelegateToLeadAndWorker(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls(callBlock("session", "start_work", `{"project":"`+p.ID+`","instructions":"Review release","name":"Review","worktree":true}`))
		}
		switch {
		case delegFrom(req, "Check packaging"):
			return answer("Packaging verified")
		case delegFrom(req, "Coordinate review"):
			if delegReplies(req) == 0 {
				return calls(callBlock("worker", "delegate", `{"role":"worker","brief":"Check packaging"}`))
			}
			if delegHasNotice(req, "") {
				return answer("Review verified")
			}
		case delegFrom(req, "Review release"):
			if delegReplies(req) == 0 {
				return calls(callBlock("lead", "delegate", `{"role":"lead","brief":"Coordinate review"}`))
			}
			if delegHasNotice(req, "") {
				return answer("Release verified")
			}
		case strings.Contains(lastText(req), "Release verified"):
			return answer("Release verified")
		default:
			return answer("Noted")
		}
		return answer("Waiting")
	})
	main := runtime.New(runtime.Options{DataDir: data})
	if _, err := main.AssistantChat(t.Context(), a.ID, "Start review", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := runtime.New(runtime.Options{DataDir: data}).ReadAssistantChat(t.Context(), a.ID)
	if err != nil || len(reloaded.Turns) != 2 || len(reloaded.Turns[0].ProjectWork) != 1 || reloaded.Turns[0].ProjectWork[0].Outcome != "completed" || !strings.Contains(reloaded.Turns[1].Answer, "Release verified") {
		t.Fatalf("expected one completed session and its report after reload: %+v, %v", reloaded, err)
	}
	assertSessionDelegation(t, gateway)
	sidebar, err := runtime.New(runtime.Options{DataDir: data, Workspace: dir}).ReadThreads(t.Context())
	if err != nil || len(sidebar.Threads) != 1 {
		t.Fatalf("expected one coding chat: %+v %v", sidebar, err)
	}
	item := sidebar.Threads[0]
	view, err := runtime.New(runtime.Options{DataDir: data, Workspace: item.Workspace}).ReadConversation(t.Context(), item.ID)
	if err != nil || len(view.Turns) != 1 || !strings.Contains(view.Turns[0].Answer, "Release verified") {
		t.Fatalf("reopened chat: %+v %v", view, err)
	}
}

func assertSessionDelegation(t *testing.T, gateway *scripted) {
	t.Helper()
	for _, step := range []struct {
		task     string
		delegate bool
		notice   string
	}{{"Review release", true, "Review verified"}, {"Coordinate review", true, "Packaging verified"}, {"Check packaging", false, ""}} {
		requests := delegRequests(gateway, step.task)
		if len(requests) == 0 {
			t.Fatalf("missing %s", step.task)
		}
		tools := delegToolNames(requests[0])
		if slices.Contains(tools, "delegate") != step.delegate {
			t.Errorf("unexpected delegation for %s: %v", step.task, tools)
		}
		for _, tool := range []string{"start_work", "start_session", "coding_chat"} {
			if slices.Contains(tools, tool) {
				t.Errorf("%s was offered %s", step.task, tool)
			}
		}
		if step.notice != "" && !slices.ContainsFunc(requests[len(requests)-1].Messages, func(m soma.Message) bool { return strings.Contains(m.Text(), step.notice) }) {
			t.Errorf("%s missing child result", step.task)
		}
	}
}
