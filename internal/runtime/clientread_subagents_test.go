package runtime_test

import (
	"encoding/json"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestConversationSubagentsEmptyRoster(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string {
		return answer("This prose says I delegated work, but I did not.")
	})
	var seen events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "hello", Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	view, err := rt.ReadConversation(t.Context(), seen.accepted(t).ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal([]byte(encode(t, view)), &envelope); err != nil {
		t.Fatal(err)
	}
	if got := string(envelope["subagents"]); got != "[]" {
		t.Errorf("subagents = %q, want []", got)
	}
}

func TestConversationSubagentsShowsLiveTreeAndSavedOutcomes(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	const (
		child = "CHILD: check the README\nKeep the wording exact."
		grand = "GRAND: verify the example"
		bad   = "OTHER: compare the headings"
	)
	gate := newDelegGate()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, grand):
			gate.hold()
			return answer("verified")
		case delegFrom(req, bad):
			return "error:scripted failure"
		case delegReplies(req) == 0 && delegFrom(req, child):
			return calls(delegBlock("nested", map[string]any{"brief": grand}))
		case delegReplies(req) == 0:
			return calls(
				delegBlock("first", map[string]any{"brief": child, "allow_delegation": true}),
				delegBlock("second", map[string]any{"brief": bad}),
			)
		default:
			return answer("finished")
		}
	})
	t.Cleanup(gate.open)
	var seen events
	failure := newDelegSignal()
	done := delegStart(deadline(t), rt, runtime.Request{Prompt: delegRootTask, Model: gateway.model()}, func(e runtime.Event) {
		seen.observe(e)
		if e.Kind == runtime.EventChildSettled && e.Child.Outcome == "failed" {
			failure.fire()
		}
	})
	finished := false
	defer func() {
		gate.open()
		if !finished {
			delegResult(t, done)
		}
	}()
	delegAwait(t, gate.arrived, "nested provider request")
	delegAwait(t, failure.ch, "sibling failure")
	root := seen.accepted(t)

	read := func(want map[string]string) map[string]runtime.SubagentItem {
		t.Helper()
		reader := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
		view, err := reader.ReadConversation(t.Context(), root.ConversationID[:8])
		if err != nil {
			t.Fatal(err)
		}
		if view.ID != root.ConversationID || len(view.Subagents) != len(want) {
			t.Fatalf("read %s: roster = %+v, want %v", view.ID, view.Subagents, want)
		}
		byBrief := make(map[string]runtime.SubagentItem, len(view.Subagents))
		for _, row := range view.Subagents {
			wantParent, wantDepth := root.RunID, 1
			if row.Brief == grand {
				wantParent, wantDepth = byBrief[child].RunID, 2
			}
			if wantParent == "" || row.ParentRunID != wantParent || row.Depth != wantDepth || row.RunID == "" ||
				row.AgentID == "" || row.Model != "test-model" || row.Status != want[row.Brief] {
				t.Errorf("unexpected row %+v; parent %s depth %d status %q", row, wantParent, wantDepth, want[row.Brief])
			}
			byBrief[row.Brief] = row
		}
		return byBrief
	}
	before := read(map[string]string{child: "running", grand: "running", bad: "failed"})
	gate.open()
	got := delegResult(t, done)
	finished = true
	if got.err != nil || got.res.Outcome != "completed" {
		t.Fatalf("root result: %+v, %v", got.res, got.err)
	}
	after := read(map[string]string{child: "completed", grand: "completed", bad: "failed"})
	for brief, old := range before {
		if got := after[brief]; got.RunID != old.RunID || got.AgentID != old.AgentID {
			t.Errorf("identity changed on reload from %+v to %+v", old, got)
		}
	}
}

func TestConversationSubagentsSharesProjectAndStandaloneReads(t *testing.T) {
	rt, workspace, data := host(t, runtime.Seams{})
	project := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, project.ID, a.ID)
	const brief = "CHECK: compare release notes"
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, brief):
			return answer("checked")
		case delegReplies(req) == 0:
			return calls(delegBlock("delegate-check", map[string]any{"brief": brief}))
		default:
			return answer("finished")
		}
	})
	for _, surface := range []string{"project", "standalone"} {
		t.Run(surface, func(t *testing.T) {
			var seen events
			opt := runtime.AgentRunOptions{ID: surface, Model: gateway.model(), Observe: seen.observe}
			var view runtime.ConversationView
			var err error
			if surface == "project" {
				chat, _, runErr := rt.ProjectAgentChat(deadline(t), project.ID, a.ID, "project chat", opt)
				if runErr != nil {
					t.Fatal(runErr)
				}
				reader := runtime.New(runtime.Options{DataDir: data, Workspace: workspace})
				view, err = reader.ReadConversation(t.Context(), chat.ConversationID)
			} else {
				if _, runErr := rt.AssistantChat(deadline(t), a.ID, "standalone chat", opt); runErr != nil {
					t.Fatal(runErr)
				}
				reader := runtime.New(runtime.Options{DataDir: data})
				view, err = reader.ReadAssistantChat(t.Context(), a.ID)
			}
			if err != nil {
				t.Fatal(err)
			}
			root := seen.accepted(t)
			child := delegOnly(t, &seen, runtime.EventChildAccepted)
			if view.ID != root.ConversationID || len(view.Subagents) != 1 {
				t.Fatalf("conversation %s: roster = %+v, want only its own child", view.ID, view.Subagents)
			}
			if row := view.Subagents[0]; row.RunID != child.RunID || row.ParentRunID != root.RunID || row.Brief != brief || row.Status != "completed" {
				t.Errorf("unexpected delegation: %+v", row)
			}
		})
	}
}
