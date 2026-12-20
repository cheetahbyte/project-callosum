package runtime_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// A client reads assistants as typed views: the list is empty without
// error, memory keeps its scope and a forgotten entry is a tombstone
// without text, an ended responsibility has an end time, and a trigger
// shows the run it started. Reading starts nothing.
func TestClientReadAssistants(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	ctx := t.Context()
	list, err := rt.ReadAssistants(ctx)
	if err != nil || list.Version != runtime.ReadVersion || encode(t, list) != `{"version":1,"assistants":[]}` {
		t.Fatalf("empty list = %s, %v", encode(t, list), err)
	}
	if _, err = rt.ReadAssistant(ctx, "nobody"); !errors.Is(err, runtime.ErrAssistantNotFound) {
		t.Fatalf("unknown assistant: %v", err)
	}

	a := createAssistant(t, rt, "tester")
	createAssistant(t, rt, "amy")
	active := assign(t, rt, a.ID, "run the checks\nand report")
	ended := assign(t, rt, a.ID, "old chore")
	if _, err = rt.EndResponsibility(ctx, ended.ID); err != nil {
		t.Fatal(err)
	}
	remember(t, rt, a.ID, "", "prefers short reports")
	scoped := remember(t, rt, a.ID, active.ID, "use go test -race")
	gone := remember(t, rt, a.ID, active.ID, "secret to forget")
	if _, err = rt.Forget(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}

	list, err = rt.ReadAssistants(ctx)
	if err != nil || len(list.Assistants) != 2 || list.Assistants[0].Name != "amy" || list.Assistants[1].ID != a.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	view, err := rt.ReadAssistant(ctx, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if view.Assistant.ID != a.ID || len(view.Memory) != 1 || view.Memory[0].Text != "prefers short reports" || view.Memory[0].Forgotten != nil {
		t.Errorf("assistant memory = %+v", view)
	}
	if len(view.Responsibilities) != 2 {
		t.Fatalf("responsibilities = %+v", view.Responsibilities)
	}
	var shown, old *runtime.ResponsibilityItem
	for i := range view.Responsibilities {
		switch view.Responsibilities[i].ID {
		case active.ID:
			shown = &view.Responsibilities[i]
		case ended.ID:
			old = &view.Responsibilities[i]
		}
	}
	if shown == nil || old == nil {
		t.Fatalf("missing responsibility in %+v", view.Responsibilities)
	}
	if shown.Objective != "run the checks\nand report" || shown.Workspace != workspace || shown.Ended != nil || len(shown.Work) != 0 {
		t.Errorf("active = %+v", *shown)
	}
	if old.Ended == nil {
		t.Errorf("ended responsibility has no end time: %+v", *old)
	}
	if len(shown.Memory) != 2 {
		t.Fatalf("scoped memory = %+v", shown.Memory)
	}
	for _, m := range shown.Memory {
		switch m.ID {
		case scoped.ID:
			if m.Text != "use go test -race" || m.Forgotten != nil {
				t.Errorf("scoped memory = %+v", m)
			}
		case gone.ID:
			if m.Text != "" || m.Forgotten == nil {
				t.Errorf("tombstone = %+v", m)
			}
		default:
			t.Errorf("unexpected memory %+v", m)
		}
	}
	if encoded := encode(t, view); strings.Contains(encoded, "secret to forget") {
		t.Errorf("a forgotten text is still in the view: %s", encoded)
	}

	w := trigger(t, rt, done(t), active.ID, "t1")
	view, err = rt.ReadAssistant(ctx, "tester")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range view.Responsibilities {
		if r.ID != active.ID {
			continue
		}
		if len(r.Work) != 1 || r.Work[0].RunID != w.RunID || r.Work[0].ConversationID != w.ConversationID || r.Work[0].Outcome != "completed" || r.Work[0].Live {
			t.Errorf("work = %+v, want run %s completed", r.Work, w.RunID)
		}
	}
}
