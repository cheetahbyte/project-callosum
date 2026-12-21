package runtime_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantFollowUpContinuesLatestExactResponsibilityAndKeepsAttribution(t *testing.T) {
	rt, ws, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	other := assign(t, rt, a.ID, "triage releases")
	gateway := newScripted(t, func(i int, _ wire.Request) string {
		return answer([]string{"OLDER_ANSWER", "TARGET_ANSWER", "OTHER_ANSWER", "NEW_ANSWER"}[i])
	})
	trigger(t, rt, gateway, r.ID, "older")
	target := trigger(t, rt, gateway, r.ID, "target")
	trigger(t, rt, gateway, other.ID, "other")
	rt = reopen(data, ws)
	var seen events
	work, res, err := rt.FollowUpResponsibility(deadline(t), r.ID, "What changed?", runtime.ResponsibilityFollowUpOptions{Model: gateway.model(), Observe: seen.observe})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("follow-up: %+v, %v", res, err)
	}
	accepted := seen.accepted(t)
	if accepted.ConversationID != target.ConversationID || accepted.FollowsRunID != target.RunID || accepted.SideOf != "" {
		t.Fatalf("accepted = %+v, target = %+v", accepted, target)
	}
	if work.RunID != accepted.RunID || work.ConversationID != target.ConversationID || work.ResponsibilityID != r.ID || work.AssistantID != a.ID || work.Outcome != "completed" {
		t.Fatalf("work = %+v", work)
	}
	view := inspectAssistant(t, reopen(data, ws), a.ID)
	if got := view.Responsibilities[0].Work; len(got) != 3 || got[2] != work {
		t.Fatalf("durable attribution = %+v", got)
	}
	messages := assistantFollowUpMessages(gateway.requests()[3])
	if !strings.Contains(messages, "TARGET_ANSWER") || !strings.Contains(messages, "What changed?") || strings.Contains(messages, "OTHER_ANSWER") || strings.Contains(messages, "OLDER_ANSWER") {
		t.Fatalf("continued context = %q", messages)
	}
}

func TestAssistantFollowUpReplayDoesNotMoveToNewerConversation(t *testing.T) {
	rt, ws, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	gateway := done(t)
	trigger(t, rt, gateway, r.ID, "first")
	opts := runtime.ResponsibilityFollowUpOptions{Model: gateway.model(), RequestID: "operator-retry"}
	first, _, err := rt.FollowUpResponsibility(deadline(t), r.ID, "Question", opts)
	if err != nil {
		t.Fatal(err)
	}
	trigger(t, rt, gateway, r.ID, "newer")
	rt = reopen(data, ws)
	replay, _, err := rt.FollowUpResponsibility(deadline(t), r.ID, "Question", opts)
	if refusal := lifeRefusal(t, err, runtime.RefusedDuplicate); refusal.RunID != first.RunID || replay != first {
		t.Errorf("replay = %+v, refusal = %+v, original = %+v", replay, refusal, first)
	}
	if w, _, err := rt.FollowUpResponsibility(deadline(t), r.ID, "Changed question", opts); err == nil || w.RunID != "" {
		t.Errorf("reused input accepted: %+v, %v", w, err)
	}
	if sent := len(gateway.requests()); sent != 3 {
		t.Errorf("requests after replay = %d, want 3", sent)
	}
}

func TestAssistantFollowUpRefusesRetryWithDifferentTarget(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	gateway := done(t)
	trigger(t, rt, gateway, r.ID, "first")
	opt := runtime.ResponsibilityFollowUpOptions{Model: gateway.model(), RequestID: "operator-target"}
	opt.Model.Model = "chosen-model"
	if _, res, err := rt.FollowUpResponsibility(deadline(t), r.ID, "Question", opt); err != nil || res.Model != "chosen-model" {
		t.Fatalf("chosen target: %+v, %v", res, err)
	}
	opt.Model.Model = ""
	if _, _, err := rt.FollowUpResponsibility(deadline(t), r.ID, "Question", opt); !errors.Is(err, runtime.ErrRequestReused) {
		t.Errorf("different choice retry = %v, want ErrRequestReused", err)
	}
	if sent := len(gateway.requests()); sent != 2 {
		t.Errorf("requests after retry = %d, want 2", sent)
	}
}

func TestAssistantFollowUpRefusesMissingAndForeignTargetsWithoutFallback(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	other := assign(t, rt, a.ID, "triage releases")
	gateway := done(t)
	trigger(t, rt, gateway, other.ID, "other")
	opts := runtime.ResponsibilityFollowUpOptions{Model: gateway.model()}
	for _, tc := range []struct {
		rt   *runtime.Runtime
		id   string
		want error
	}{
		{rt, r.ID[:8], runtime.ErrResponsibilityNotFound},
		{rt, r.ID, runtime.ErrResponsibilityNoConversation},
		{reopen(data, t.TempDir()), other.ID, runtime.ErrResponsibilityElsewhere},
	} {
		if w, _, err := tc.rt.FollowUpResponsibility(deadline(t), tc.id, "Question", opts); !errors.Is(err, tc.want) || w.RunID != "" {
			t.Errorf("follow-up: work=%+v err=%v, want %v", w, err, tc.want)
		}
	}
	if sent := len(gateway.requests()); sent != 1 {
		t.Fatalf("requests after refusals = %d, want 1", sent)
	}
}

func TestAssistantFollowUpRefusesLiveTargetWithoutAnsweringOrSteering(t *testing.T) {
	rt, ws, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	target := trigger(t, rt, gateway, r.ID, "target")
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model(), Conversation: target.ConversationID}, g)
	live := run.seen.accepted(t)
	_, _, err := reopen(data, ws).FollowUpResponsibility(deadline(t), r.ID, "Question", runtime.ResponsibilityFollowUpOptions{Model: gateway.model()})
	if refused := lifeRefusal(t, err, runtime.RefusedConversationLive); refused.RunID != live.RunID {
		t.Errorf("refused = %+v, live = %+v", refused, live)
	}
	if result, runErr := run.finish(t, g); runErr != nil || result.Outcome != inference.OutcomeCompleted {
		t.Fatalf("original run: %+v, %v", result, runErr)
	}
	rec, err := rt.RunRecord(t.Context(), live.RunID)
	if err != nil || len(rec.Steering) != 0 || len(gateway.requests()) != 2 {
		t.Fatalf("live run was affected: steering=%+v requests=%d error=%v", rec.Steering, len(gateway.requests()), err)
	}
}

func TestAssistantFollowUpRefreshesScopedMemoryWithoutChangingHistory(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	r := assign(t, rt, a.ID, "triage the build")
	other := assign(t, rt, a.ID, "triage releases")
	old := remember(t, rt, a.ID, r.ID, "OLD_MEMORY")
	remember(t, rt, a.ID, other.ID, "UNRELATED_MEMORY")
	gateway := done(t)
	target := trigger(t, rt, gateway, r.ID, "target")
	if _, err := rt.Forget(t.Context(), old.ID); err != nil {
		t.Fatal(err)
	}
	current := remember(t, rt, a.ID, "", "CURRENT_ASSISTANT_MEMORY")
	remember(t, rt, a.ID, r.ID, "CURRENT_SCOPED_MEMORY")
	follow := func(prompt string) string {
		t.Helper()
		_, result, err := rt.FollowUpResponsibility(deadline(t), r.ID, prompt, runtime.ResponsibilityFollowUpOptions{Model: gateway.model()})
		if err != nil || result.Outcome != inference.OutcomeCompleted {
			t.Fatalf("follow-up: %+v, %v", result, err)
		}
		requests := gateway.requests()
		return assistantFollowUpMessages(requests[len(requests)-1])
	}
	first := follow("What changed?")
	for _, want := range []string{"CURRENT_ASSISTANT_MEMORY", "CURRENT_SCOPED_MEMORY", r.Objective, a.ID, r.ID} {
		if !strings.Contains(first, want) {
			t.Errorf("model input missing %q", want)
		}
	}
	for _, unwanted := range []string{"OLD_MEMORY", "UNRELATED_MEMORY"} {
		if strings.Contains(first, unwanted) {
			t.Errorf("model input contains %q", unwanted)
		}
	}
	if _, err := rt.Forget(t.Context(), current.ID); err != nil {
		t.Fatal(err)
	}
	second := follow("And now?")
	if strings.Contains(second, "CURRENT_ASSISTANT_MEMORY") || !strings.Contains(second, "What changed?") {
		t.Errorf("second follow-up context = %q", second)
	}
	turns, err := rt.Turns(t.Context(), target.ConversationID)
	if err != nil || len(turns) != 3 || !strings.Contains(turns[0].Prompt, "OLD_MEMORY") || turns[1].Prompt != "What changed?" || turns[1].Snapshot != "" || turns[2].Prompt != "And now?" || turns[2].Snapshot != "" {
		t.Fatalf("durable turns = %+v, %v", turns, err)
	}
	view := inspectAssistant(t, rt, a.ID)
	if len(view.Memory) != 1 || len(view.Responsibilities[0].Memory) != 2 || len(view.Responsibilities[1].Memory) != 1 {
		t.Fatalf("follow-up wrote memory: %+v", view)
	}
}

func assistantFollowUpMessages(req wire.Request) string {
	var b strings.Builder
	for _, msg := range req.Messages {
		for _, block := range msg.Blocks {
			b.WriteString(block.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
