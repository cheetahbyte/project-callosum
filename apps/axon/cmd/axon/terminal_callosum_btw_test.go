package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"
)

func TestCallosumBtwAnswersIdleAndBusyWithoutTouchingTheSession(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "idle", true: "busy"}[running], func(t *testing.T) {
			h, s := startCallosumSession(t)
			main := "run-main"
			s.mu.Lock()
			s.state.SessionID, s.model, s.state.ReadOnly = "conv", "other", true
			if running {
				s.state.Running, s.state.OperationID = true, &main
			}
			before := s.state
			s.mu.Unlock()

			h.frames <- textFrame(1, "Because.")
			h.frames <- outcomeFrame(2, client.Result{Outcome: "completed", Usage: &client.Usage{Input: 7, Output: 3}})
			answer, usage, err := s.Aside(t.Context(), "why?")
			if err != nil || answer != "Because." || usage.Input != 7 || usage.Output != 3 {
				t.Fatalf("aside = %q, %+v, %v", answer, usage, err)
			}
			req := callosumReceive(t, h.starts, "side question")
			want := client.StartRequest{RequestID: req.RequestID, Workspace: req.Workspace, Prompt: "why?", ConversationID: "conv", Aside: true}
			if got, expected := dumpStart(t, req), dumpStart(t, want); got != expected {
				t.Errorf("start = %s, want %s", got, expected)
			}
			if after, _ := s.State(t.Context()); !reflect.DeepEqual(after, before) {
				t.Errorf("session state = %+v, want %+v", after, before)
			}
			select {
			case n := <-s.notes:
				t.Errorf("the side question reached the transcript: %s", describeNote(n))
			default:
			}
		})
	}
}

func TestCallosumBtwCancelStopsOnlyTheSideRun(t *testing.T) {
	h, s := startCallosumSession(t)
	s.mu.Lock()
	s.state.SessionID = "conv"
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	failed := make(chan error, 1)
	go func() {
		_, _, err := s.Aside(ctx, "why?")
		failed <- err
	}()
	callosumReceive(t, h.starts, "side question")
	cancel()
	if id := callosumReceive(t, h.cancels, "cancellation"); id != "run-why?" {
		t.Errorf("cancelled %q", id)
	}
	if err := callosumReceive(t, failed, "cancelled side question"); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
}

func TestCallosumBtwReportsFailures(t *testing.T) {
	h, s := startCallosumSession(t)
	if _, _, err := s.Aside(t.Context(), "why?"); err == nil || !strings.Contains(err.Error(), "nothing was sent") {
		t.Errorf("without a conversation: %v", err)
	}
	s.mu.Lock()
	s.state.SessionID = "conv"
	s.mu.Unlock()
	h.frames <- outcomeFrame(1, client.Result{Outcome: "failed", Failure: &client.Failure{Message: "rate limited"}})
	if _, _, err := s.Aside(t.Context(), "why?"); err == nil || err.Error() != "rate limited" {
		t.Errorf("failed run: %v", err)
	}
	h.mu.Lock()
	h.refuse = true
	h.mu.Unlock()
	if _, _, err := s.Aside(t.Context(), "why?"); err == nil || !strings.Contains(err.Error(), "start refused") {
		t.Errorf("refused run: %v", err)
	}
}

func TestCallosumResumePickerLeavesOutSideQuestions(t *testing.T) {
	h, s := startCallosumSession(t)
	h.mu.Lock()
	h.saved = []client.ConversationSummary{{ID: "side", SideOf: "conv"}, {ID: "conv"}}
	h.mu.Unlock()
	rows, err := s.Sessions(t.Context(), h.workspace)
	if err != nil || len(rows) != 1 || rows[0].ID != "conv" {
		t.Errorf("sessions = %+v, %v", rows, err)
	}
}

func dumpStart(t *testing.T, req client.StartRequest) string {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
