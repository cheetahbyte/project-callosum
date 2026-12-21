package runtime_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestFollowUpByNameRefusesMissingNamesAndLocalResponsibilities(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	ended := assign(t, rt, a.ID, "closed investigation")
	foreign := reopen(data, t.TempDir())
	foreignResp := assign(t, foreign, a.ID, "different checkout")
	gateway := done(t)
	trigger(t, rt, gateway, ended.ID, "ended")
	trigger(t, foreign, gateway, foreignResp.ID, "foreign")
	if _, err := rt.EndResponsibility(t.Context(), ended.ID); err != nil {
		t.Fatal(err)
	}
	opts := runtime.ResponsibilityFollowUpOptions{Model: gateway.model()}
	for _, tc := range []struct {
		name string
		want error
	}{
		{"Ada", runtime.ErrAssistantNotFound},
		{"ad", runtime.ErrAssistantNotFound},
		{"ada ", runtime.ErrAssistantNotFound},
		{"ada", runtime.ErrNoActiveResponsibility},
	} {
		if work, _, err := rt.FollowUpByName(deadline(t), tc.name, "What changed?", opts); !errors.Is(err, tc.want) || work.ID != "" {
			t.Errorf("ask %q: work=%+v err=%v, want %v", tc.name, work, err, tc.want)
		}
	}
	if sent := len(gateway.requests()); sent != 2 {
		t.Fatalf("requests after refusals = %d, want 2", sent)
	}
}

func TestFollowUpByNameRefusesReassignmentBeforeAdmission(t *testing.T) {
	rt, ws, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	original := assign(t, rt, a.ID, "triage the build")
	gateway := done(t)
	started := trigger(t, rt, gateway, original.ID, "original")
	var replacement runtime.Responsibility
	asking := runtime.New(runtime.Options{DataDir: data, Workspace: ws, Seams: runtime.Seams{Barrier: func(at string) {
		if at != "before-input" {
			return
		}
		if _, err := rt.EndResponsibility(t.Context(), original.ID); err != nil {
			t.Fatal(err)
		}
		replacement = assign(t, rt, a.ID, "triage releases")
	}}})
	var accepted bool
	work, _, err := asking.FollowUpByName(deadline(t), "ada", "What changed?", runtime.ResponsibilityFollowUpOptions{Model: gateway.model(), Observe: func(e runtime.Event) {
		accepted = accepted || e.Kind == runtime.EventAccepted
	}})
	if replacement.ID == "" {
		t.Fatal("reassignment did not run before admission")
	}
	if !errors.Is(err, runtime.ErrResponsibilityEnded) || work.ID != "" || accepted {
		t.Fatalf("ask: work=%+v err=%v accepted=%t, want ended without acceptance", work, err, accepted)
	}
	turns, readErr := rt.Turns(t.Context(), started.ConversationID)
	if sent := len(gateway.requests()); sent != 1 || readErr != nil || len(turns) != 1 {
		t.Fatalf("refusal affected history or inference: requests=%d turns=%d error=%v", sent, len(turns), readErr)
	}
}

func TestFollowUpByNameListsAmbiguousChoicesWithoutPreferringExistingWork(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	started := assign(t, rt, a.ID, "triage the build")
	unstarted := assign(t, rt, a.ID, "triage releases")
	gateway := done(t)
	trigger(t, rt, gateway, started.ID, "target")
	work, _, err := rt.FollowUpByName(deadline(t), "ada", "What changed?", runtime.ResponsibilityFollowUpOptions{Model: gateway.model()})
	if !errors.Is(err, runtime.ErrResponsibilityAmbiguous) || work.ID != "" {
		t.Fatalf("ask: work=%+v err=%v, want ambiguity", work, err)
	}
	ambiguous, ok := errors.AsType[*runtime.AmbiguousResponsibilitiesError](err)
	if !ok || len(ambiguous.Choices) != 2 || ambiguous.Choices[0] != started || ambiguous.Choices[1] != unstarted {
		t.Fatalf("choices = %+v, want both active responsibilities in assignment order", ambiguous)
	}
	if sent := len(gateway.requests()); sent != 1 {
		t.Fatalf("requests after ambiguity = %d, want 1", sent)
	}
}

func TestFollowUpByNameContinuesOnlyTheExactActiveResponsibilityInThisCheckout(t *testing.T) {
	rt, ws, data := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	other := createAssistant(t, rt, "Ada")
	target := assign(t, rt, a.ID, "triage the build")
	ended := assign(t, rt, a.ID, "closed investigation")
	otherLocal := assign(t, rt, other.ID, "different assistant")
	foreign := reopen(data, t.TempDir())
	foreignResp := assign(t, foreign, a.ID, "different checkout")
	remember(t, rt, a.ID, target.ID, "TARGET_MEMORY")
	remember(t, rt, a.ID, ended.ID, "ENDED_MEMORY")
	remember(t, rt, other.ID, otherLocal.ID, "OTHER_ASSISTANT_MEMORY")
	remember(t, foreign, a.ID, foreignResp.ID, "FOREIGN_MEMORY")
	gateway := newScripted(t, func(i int, _ wire.Request) string {
		return answer([]string{"TARGET_ANSWER", "ENDED_ANSWER", "OTHER_ANSWER", "FOREIGN_ANSWER", "FOLLOW_UP_ANSWER"}[i])
	})
	started := trigger(t, rt, gateway, target.ID, "target")
	trigger(t, rt, gateway, ended.ID, "ended")
	trigger(t, rt, gateway, otherLocal.ID, "other-assistant")
	trigger(t, foreign, gateway, foreignResp.ID, "foreign")
	if _, err := rt.EndResponsibility(t.Context(), ended.ID); err != nil {
		t.Fatal(err)
	}
	var seen events
	work, res, err := reopen(data, ws).FollowUpByName(deadline(t), "ada", "What changed?", runtime.ResponsibilityFollowUpOptions{Model: gateway.model(), Observe: seen.observe})
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("ask: %+v, %v", res, err)
	}
	if accepted := seen.accepted(t); accepted.FollowsRunID != started.RunID || accepted.SideOf != "" || work.RunID != accepted.RunID {
		t.Fatalf("accepted = %+v, work = %+v, started = %+v", accepted, work, started)
	}
	if work.AssistantID != a.ID || work.ResponsibilityID != target.ID || work.ConversationID != started.ConversationID || work.Outcome != "completed" {
		t.Fatalf("work = %+v", work)
	}
	requests := gateway.requests()
	if len(requests) != 5 {
		t.Fatalf("requests = %d, want 5", len(requests))
	}
	messages := assistantFollowUpMessages(requests[4])
	for _, want := range []string{"TARGET_ANSWER", "TARGET_MEMORY", "What changed?"} {
		if !strings.Contains(messages, want) {
			t.Errorf("model input missing %q", want)
		}
	}
	for _, unwanted := range []string{"ENDED_ANSWER", "ENDED_MEMORY", "OTHER_ANSWER", "OTHER_ASSISTANT_MEMORY", "FOREIGN_ANSWER", "FOREIGN_MEMORY"} {
		if strings.Contains(messages, unwanted) {
			t.Errorf("model input contains %q", unwanted)
		}
	}
}
