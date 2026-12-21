package history

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAssistantFollowUpUsesFreshMarkdownWithoutRewritingHistory(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	a, err := s.CreateAssistant(ctx, "ada")
	must(t, err)
	r, err := s.Assign(ctx, a.ID, "/ws", "triage issues")
	must(t, err)
	m, err := s.Remember(ctx, "/ws", a.ID, r.ID, "old memory")
	must(t, err)
	finishAssistantTrigger(t, s, r.ID, "trigger prompt containing old memory")
	path, err := s.MemoryPath(ctx, m.ID)
	must(t, err)
	must(t, os.WriteFile(path, []byte("edited memory"), 0o600))
	route, err := s.AssistantFollowUpTarget(ctx, "/ws", r.ID)
	must(t, err)
	pending, err := s.Begin(ctx, bind("/ws"), route.ConversationID, "next", Options{
		Tools: true, ClientRequest: "follow-up", AssistantRoute: &route,
	})
	must(t, err)
	if current := pending.ContextPrefix(); !strings.Contains(current, "edited memory") || strings.Contains(current, "old memory") || strings.Contains(pending.Prior[0].Prompt, "old memory") {
		t.Fatalf("follow-up context = %q; prior prompt = %q", current, pending.Prior[0].Prompt)
	}
	closePending(t, pending)
	turns, err := s.Show(ctx, "/ws", route.ConversationID)
	must(t, err)
	if turns[0].Prompt != "trigger prompt containing old memory" {
		t.Fatalf("immutable prompt: %q", turns[0].Prompt)
	}
}

func TestAssistantFollowUpTargetRefusesEquallyRecentConversations(t *testing.T) {
	s := open(t, t.TempDir())
	s.now = func() time.Time { return time.Unix(100, 0) }
	a, err := s.CreateAssistant(t.Context(), "ada")
	must(t, err)
	r, err := s.Assign(t.Context(), a.ID, "/ws", "triage issues")
	must(t, err)
	finishAssistantTrigger(t, s, r.ID, "first")
	finishAssistantTrigger(t, s, r.ID, "second")
	if route, err := s.AssistantFollowUpTarget(t.Context(), "/ws", r.ID); !errors.Is(err, ErrResponsibilityAmbiguous) || route.ConversationID != "" {
		t.Fatalf("ambiguous selection: route=%+v error=%v", route, err)
	}
}

func TestAssistantFollowUpAdmissionRefusesStaleRouteWithoutAttribution(t *testing.T) {
	s := open(t, t.TempDir())
	now := time.Unix(100, 0)
	s.now = func() time.Time { return now }
	a, err := s.CreateAssistant(t.Context(), "ada")
	must(t, err)
	r, err := s.Assign(t.Context(), a.ID, "/ws", "triage issues")
	must(t, err)
	finishAssistantTrigger(t, s, r.ID, "first")
	old, err := s.AssistantFollowUpTarget(t.Context(), "/ws", r.ID)
	must(t, err)
	now = now.Add(time.Second)
	finishAssistantTrigger(t, s, r.ID, "newer")
	_, err = s.Begin(t.Context(), bind("/ws"), old.ConversationID, "Question", Options{
		Tools: true, ClientRequest: "stale", AssistantRoute: &old,
	})
	if !errors.Is(err, ErrResponsibilityTargetChanged) {
		t.Fatalf("stale admission = %v", err)
	}
	view, err := s.ViewAssistant(t.Context(), a.ID)
	must(t, err)
	if work := view.Responsibilities[0].Work; len(work) != 2 {
		t.Fatalf("stale admission recorded assistant work: %+v", work)
	}
	turns, err := s.Show(t.Context(), "/ws", old.ConversationID)
	must(t, err)
	if len(turns) != 1 {
		t.Fatalf("stale admission recorded a turn: %+v", turns)
	}
}

func TestAssistantFollowUpRefusesConversationAfterProjectTakeover(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	a, err := s.CreateAssistant(ctx, "ada")
	must(t, err)
	b, err := s.CreateAssistant(ctx, "bob")
	must(t, err)
	r, err := s.Assign(ctx, a.ID, "/ws", "triage issues")
	must(t, err)
	finishAssistantTrigger(t, s, r.ID, "first")
	route, err := s.AssistantFollowUpTarget(ctx, "/ws", r.ID)
	must(t, err)
	project, err := s.CreateProject(ctx, "/ws", "my project")
	must(t, err)
	_, err = s.AddProjectAgent(ctx, project.ID, b.ID)
	must(t, err)
	_, err = s.TakeOver(ctx, "/ws", project.ID, b.ID, route.ConversationID)
	must(t, err)
	if _, selectionErr := s.AssistantFollowUpTarget(ctx, "/ws", r.ID); !errors.Is(selectionErr, ErrResponsibilityOwnershipConflict) {
		t.Fatalf("selection after takeover = %v", selectionErr)
	}
	_, err = s.Begin(ctx, bind("/ws"), route.ConversationID, "Question", Options{
		Tools: true, ClientRequest: "stale", AssistantRoute: &route,
	})
	if !errors.Is(err, ErrResponsibilityOwnershipConflict) {
		t.Fatalf("admission racing takeover = %v", err)
	}
}

func finishAssistantTrigger(t *testing.T, s *Store, responsibility, id string) {
	t.Helper()
	ctx := t.Context()
	_, err := s.BeginAssistantWork(ctx, "/ws", responsibility, id, "req-"+id)
	must(t, err)
	p, err := s.Begin(ctx, bind("/ws"), "", id, Options{Tools: true, ClientRequest: "req-" + id, AssistantTriggerID: id})
	must(t, err)
	must(t, p.Finish(ctx, "done", "completed"))
	closePending(t, p)
}
