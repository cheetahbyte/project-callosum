package runtime_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestQuestionReturnsToProjectWorkFromItsOriginatingChat(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case strings.Contains(lastText(req), "Runtime notification"):
			return answer("Reported")
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			if strings.Contains(allText(req), "ship on Tuesday") {
				return answer("Completed")
			}
			return calls(callBlock("decision", "ask_user", `{"question":"Which release window?","options":[{"id":"mon","label":"Monday","preview":"Early access"},{"id":"fri","label":"Friday","preview":"More testing"}],"recommended":"fri","reason":"More time for testing"}`))
		default:
			if strings.HasSuffix(lastText(req), "Plan release") {
				return calls(startWork("work", s.crumble.ID, "Plan release"))
			}
			return answer("Requested")
		}
	})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.chat.AssistantChat(ctx, s.assistant.ID, "Plan release", runtime.AgentRunOptions{
			Model: gateway.model(), Questions: true,
		})
		done <- err
	}()
	client := runtime.New(runtime.Options{DataDir: s.data})
	q := waitUserQuestion(ctx, t, client, done)
	chat, err := client.ReadAssistantChat(ctx, s.assistant.ID)
	if err != nil || q.ConversationID != chat.ID || q.Project != "crumble" || q.Recommended != "fri" || q.Options[1].Preview != "More testing" {
		t.Fatalf("question=%+v chat=%+v err=%v", q, chat, err)
	}
	if err = client.AnswerUserQuestion(ctx, q.ID, runtime.UserAnswer{OptionID: "unknown"}); err == nil {
		t.Fatal("invalid choice accepted")
	}
	if err = client.AnswerUserQuestion(ctx, q.ID, runtime.UserAnswer{Custom: "ship on Tuesday"}); err != nil {
		t.Fatal(err)
	}
	if err = client.AnswerUserQuestion(ctx, q.ID, runtime.UserAnswer{OptionID: "mon"}); !errors.Is(err, runtime.ErrQuestionUnavailable) {
		t.Fatalf("second answer: %v", err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(allText(gateway.requests()[3]), "ship on Tuesday") {
		t.Fatal("work never received answer")
	}
}

func TestQuestionCannotBeAnsweredAfterCancellation(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := newScripted(t, func(_ int, _ wire.Request) string {
		return calls(callBlock("decision", "ask_user", `{"question":"Which branch?","options":[{"id":"a","label":"A"},{"id":"b","label":"B"}]}`))
	})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		result, err := s.chat.AssistantChat(ctx, s.assistant.ID, "Ask a question", runtime.AgentRunOptions{Model: gateway.model(), Questions: true})
		if err == nil && result.Outcome != inference.OutcomeCancelled {
			err = fmt.Errorf("unexpected outcome: %s", result.Outcome)
		}
		done <- err
	}()
	client := runtime.New(runtime.Options{DataDir: s.data})
	q := waitUserQuestion(ctx, t, client, done)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := client.AnswerUserQuestion(t.Context(), q.ID, runtime.UserAnswer{OptionID: "a"}); !errors.Is(err, runtime.ErrQuestionUnavailable) {
		t.Fatalf("cancelled question accepted: %v", err)
	}
	view, err := client.ReadUserQuestions(t.Context())
	if err != nil || len(view.Questions) != 0 {
		t.Fatalf("cancelled question remains visible: %+v, %v", view, err)
	}
}

func waitUserQuestion(ctx context.Context, t *testing.T, client *runtime.Runtime, done <-chan error) runtime.UserQuestion {
	t.Helper()
	for {
		view, err := client.ReadUserQuestions(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(view.Questions) > 0 {
			return view.Questions[0]
		}
		select {
		case err := <-done:
			t.Fatalf("run ended before asking: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestOrdinaryRunAsksOnlyWhenItsRequestOptsIn(t *testing.T) {
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if strings.Contains(allText(req), "Friday it is") {
			return answer("Planned")
		}
		return calls(callBlock("decision", "ask_user", `{"question":"Which day?","options":[{"id":"mon","label":"Monday"},{"id":"fri","label":"Friday"}]}`))
	})
	rt := runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir()})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		result, err := rt.Run(ctx, runtime.Request{Prompt: "Plan", Model: gateway.model(), Questions: true}, nil)
		if err == nil && result.Outcome != inference.OutcomeCompleted {
			err = fmt.Errorf("outcome %s", result.Outcome)
		}
		done <- err
	}()
	q := waitUserQuestion(ctx, t, rt, done)
	if q.RunID == "" || q.ConversationID == "" || q.CodingConversationID != "" || q.Question != "Which day?" {
		t.Errorf("question = %+v", q)
	}
	if err := rt.AnswerUserQuestion(ctx, q.ID, runtime.UserAnswer{Custom: "Friday it is"}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var refused *inference.InputError
	for name, req := range map[string]runtime.Request{
		"ephemeral": {Ephemeral: true}, "side question": {AskDuring: q.RunID}, "follow-up": {Conversation: q.ConversationID, FollowUpDuring: q.RunID},
	} {
		req.Prompt, req.Model, req.Questions = "Plan", gateway.model(), true
		if _, err := rt.Run(ctx, req, nil); !errors.As(err, &refused) || refused.Field != "questions" {
			t.Errorf("%s with questions = %v, want a refusal", name, err)
		}
	}
}
