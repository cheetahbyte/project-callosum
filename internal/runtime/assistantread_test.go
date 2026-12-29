package runtime_test

import (
	"errors"
	"path/filepath"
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
	remember(t, rt, a.ID, "prefers short reports")

	list, err = rt.ReadAssistants(ctx)
	if err != nil || len(list.Assistants) != 2 || list.Assistants[0].Name != "amy" || list.Assistants[1].ID != a.ID {
		t.Fatalf("list = %+v, %v", list, err)
	}
	if got := list.Assistants[0].Projects; got == nil || len(got) != 0 {
		t.Errorf("unassigned assistant lists projects %+v, want an empty list", got)
	}
	project := createProject(t, rt)
	addAgent(t, rt, project.ID, a.ID)
	if list, err = rt.ReadAssistants(ctx); err != nil || len(list.Assistants[1].Projects) != 1 || list.Assistants[1].Projects[0].ID != project.ID {
		t.Fatalf("listed projects = %+v, %v", list, err)
	}
	view, err := rt.ReadAssistant(ctx, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if view.Assistant.ID != a.ID || view.Memory.Text != "prefers short reports\n" || !filepath.IsAbs(view.Memory.Path) || view.Memory.Problem != "" {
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
