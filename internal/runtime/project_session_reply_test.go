package runtime_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestProjectChatReportingFailurePreservesWorkAndAllowsNextTurn(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "agent")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("start", "start_session", `{"instructions":"Check notes"}`))
		case 1:
			return answer("Starting the check.")
		case 2:
			return answer("Work completed successfully.")
		case 3:
			return "invalid response"
		default:
			return answer("Normal follow-up.")
		}
	})
	ctx := deadline(t)
	opt := runtime.AgentRunOptions{ID: "launch", Model: gateway.model()}
	chat, result, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "Check notes separately", opt)
	if err == nil || !strings.Contains(err.Error(), "could not report separate session") || result.Text != "Starting the check." {
		t.Fatalf("original answer = %q, err = %v", result.Text, err)
	}
	view, err := rt.ReadConversation(ctx, chat.ConversationID)
	if err != nil || len(view.Turns) != 1 || view.Turns[0].ProjectSession == nil || view.Turns[0].ProjectSession.Outcome != "completed" {
		t.Fatalf("transcript should show successful work, without a failed assistant reply: %+v, %v", view, err)
	}
	opt.ID, opt.ExpectedRunID = "follow-up", view.Turns[0].RunID
	if _, result, err = rt.ProjectAgentChat(ctx, p.ID, a.ID, "Thanks", opt); err != nil || result.Text != "Normal follow-up." {
		t.Fatalf("next turn from last visible run: %q, %v", result.Text, err)
	}
}

func TestProjectChatDoesNotReportAfterCancellationOrRemoval(t *testing.T) {
	for _, reason := range []string{"cancelled", "removed"} {
		t.Run(reason, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			p := createProject(t, rt)
			a := createAssistant(t, rt, "agent")
			addAgent(t, rt, p.ID, a.ID)
			gateway := newScripted(t, func(n int, _ wire.Request) string {
				if n == 0 {
					return calls(callBlock("start", "start_session", `{"instructions":"Check notes"}`))
				}
				return answer("Done.")
			})
			ctx, cancel := context.WithCancel(deadline(t))
			defer cancel()
			chat, _, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "Check notes separately", runtime.AgentRunOptions{
				Model: gateway.model(), Observe: func(e runtime.Event) {
					if e.Kind != runtime.EventProjectSessionEnded {
						return
					}
					if reason == "cancelled" {
						cancel()
					} else if _, err := rt.RemoveProjectAgent(ctx, p.ID, a.ID); err != nil {
						t.Error(err)
					}
				},
			})
			if reason == "cancelled" && !errors.Is(err, context.Canceled) || reason == "removed" && err == nil {
				t.Fatalf("reporting error = %v", err)
			}
			view, readErr := rt.ReadConversation(t.Context(), chat.ConversationID)
			if readErr != nil || len(view.Turns) != 1 || len(gateway.requests()) != 3 || view.Turns[0].ProjectSession == nil || view.Turns[0].ProjectSession.Outcome != "completed" {
				t.Fatalf("want completed work without reporting: %+v, %v, %d model requests", view, readErr, len(gateway.requests()))
			}
		})
	}
}
