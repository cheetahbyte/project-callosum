package runtime_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestRemoveAssistantPreservesNotesAndWorkAcrossRestart(t *testing.T) {
	rt, workspace, home := host(t, runtime.Seams{})
	other := reopen(home, t.TempDir())
	ctx := t.Context()
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bert")
	note := remember(t, rt, a.ID, "", "Keep this note")
	r := assign(t, other, a.ID, "Check changes")
	p, err := other.CreateProject(ctx, "other-project")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.AddProjectAgent(ctx, p.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RemoveAssistant(ctx, a.Name); !errors.Is(err, runtime.ErrAssistantInUse) || !strings.Contains(err.Error(), "assistant end "+r.ID) {
		t.Fatalf("remove with cross-workspace responsibility: %v", err)
	}
	work := trigger(t, other, done(t), r.ID, "old-work")
	if _, err := other.EndResponsibility(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.RemoveAssistant(ctx, a.Name); !errors.Is(err, runtime.ErrAssistantInUse) || !strings.Contains(err.Error(), "project agent remove -- NAME") || !strings.Contains(err.Error(), p.Name) {
		t.Fatalf("remove with cross-workspace project membership: %v", err)
	}
	if _, err := other.RemoveProjectAgent(ctx, p.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := rt.RemoveAssistant(canceled, a.Name); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled removal: %v", err)
	}
	if got, err := rt.RemoveAssistant(ctx, a.Name); err != nil || got.ID != a.ID {
		t.Fatalf("remove: %+v, %v", got, err)
	}
	restarted := reopen(home, workspace)
	if list, err := restarted.Assistants(ctx); err != nil || len(list) != 1 || list[0].ID != b.ID {
		t.Fatalf("active assistants: %+v, %v", list, err)
	}
	if _, err := restarted.AssistantByName(ctx, a.Name); !errors.Is(err, runtime.ErrAssistantNotFound) {
		t.Fatalf("archived lookup: %v", err)
	}
	if _, err := restarted.CreateAssistant(ctx, a.Name); !errors.Is(err, runtime.ErrAssistantExists) {
		t.Fatalf("archived name reuse: %v", err)
	}
	if _, err := restarted.RemoveAssistant(ctx, a.Name); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("repeated removal: %v", err)
	}
	if _, err := restarted.RemoveAssistant(ctx, "missing"); !errors.Is(err, runtime.ErrAssistantNotFound) {
		t.Fatalf("unknown name: %v", err)
	}
	if _, err := restarted.Assign(ctx, a.ID, "new work"); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("assign by stale ID: %v", err)
	}
	if _, err := restarted.Remember(ctx, a.ID, "", "new note"); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("remember by stale ID: %v", err)
	}
	if _, err := restarted.AddProjectAgent(ctx, p.ID, a.ID); !errors.Is(err, runtime.ErrAssistantArchived) {
		t.Fatalf("project add by stale ID: %v", err)
	}
	v := inspectAssistant(t, restarted, a.ID)
	if len(v.Memory) != 1 || v.Memory[0].ID != note.ID || v.Memory[0].Text != note.Text || len(v.Responsibilities) != 1 {
		t.Fatalf("archived view: %+v", v)
	}
	saved := v.Responsibilities[0]
	if !saved.Ended() || len(saved.Work) != 1 || saved.Work[0].RunID != work.RunID || saved.Work[0].ConversationID != work.ConversationID {
		t.Fatalf("archived work: %+v", saved)
	}
}

func TestRemoveAssistantRefusesLiveWorkAfterResponsibilityEnds(t *testing.T) {
	rt, workspace, home := host(t, runtime.Seams{})
	other := reopen(home, workspace)
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "Check changes")
	var checked bool
	gateway := done(t)
	work, _, err := rt.Trigger(deadline(t), r.ID, runtime.TriggerOptions{
		Model: gateway.model(), Observe: func(e runtime.Event) {
			if e.Kind != runtime.EventAccepted {
				return
			}
			checked = true
			if _, err := other.EndResponsibility(t.Context(), r.ID); err != nil {
				t.Error(err)
				return
			}
			if _, err := other.RemoveAssistant(t.Context(), a.Name); !errors.Is(err, runtime.ErrAssistantInUse) || !strings.Contains(err.Error(), e.Accepted.RunID) {
				t.Errorf("remove during live run: %v", err)
			}
		},
	})
	if err != nil || !checked || work.RunID == "" {
		t.Fatalf("run: %+v, %v; observed acceptance: %t", work, err, checked)
	}
	if _, err := other.RemoveAssistant(t.Context(), a.Name); err != nil {
		t.Fatalf("remove after run settles: %v", err)
	}
}

func TestRemoveAssistantWinsAgainstPreparedProjectAssignment(t *testing.T) {
	var detachAndRemove func()
	rt, workspace, home := host(t, runtime.Seams{Barrier: func(stage string) {
		if stage == "after-agent-record" {
			detachAndRemove()
		}
	}})
	ctx := t.Context()
	a := createAssistant(t, rt, "ada")
	p, err := rt.CreateProject(ctx, "project")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.AddProjectAgent(ctx, p.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	other := reopen(home, workspace)
	var removeErr error
	detachAndRemove = func() {
		if _, removeErr = other.RemoveProjectAgent(ctx, p.ID, a.ID); removeErr == nil {
			_, removeErr = other.RemoveAssistant(ctx, a.Name)
		}
	}
	gateway := done(t)
	work, _, err := rt.AssignWork(deadline(t), p.ID, a.ID, "Check changes", runtime.AgentRunOptions{Model: gateway.model()})
	if removeErr != nil || !errors.Is(err, runtime.ErrNotProjectAgent) || work.RunID != "" || len(gateway.requests()) != 0 {
		t.Fatalf("prepared assignment: work %+v, admission error %v, removal error %v, requests %d", work, err, removeErr, len(gateway.requests()))
	}
}

func TestRemoveAssistantRefusesLiveProjectWorkAfterDetachment(t *testing.T) {
	rt, workspace, home := host(t, runtime.Seams{})
	other := reopen(home, workspace)
	ctx := t.Context()
	a := createAssistant(t, rt, "ada")
	p, err := rt.CreateProject(ctx, "project")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = rt.AddProjectAgent(ctx, p.ID, a.ID); err != nil {
		t.Fatal(err)
	}
	gateway := done(t)
	var checked bool
	work, _, err := rt.AssignWork(deadline(t), p.ID, a.ID, "Check changes", runtime.AgentRunOptions{
		Model: gateway.model(), Observe: func(e runtime.Event) {
			if e.Kind != runtime.EventAccepted {
				return
			}
			checked = true
			if _, detachErr := other.RemoveProjectAgent(ctx, p.ID, a.ID); detachErr != nil {
				t.Error(detachErr)
				return
			}
			if _, removeErr := other.RemoveAssistant(ctx, a.Name); !errors.Is(removeErr, runtime.ErrAssistantInUse) || !strings.Contains(removeErr.Error(), e.Accepted.RunID) {
				t.Errorf("remove during live project run: %v", removeErr)
			}
		},
	})
	if err != nil || !checked || work.RunID == "" {
		t.Fatalf("project run: %+v, %v; observed acceptance: %t", work, err, checked)
	}
	if _, err := other.RemoveAssistant(ctx, a.Name); err != nil {
		t.Fatalf("remove after project run settles: %v", err)
	}
}
