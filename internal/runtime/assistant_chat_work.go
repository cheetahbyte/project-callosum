package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// MaxChatWorkStarts bounds the projects one main-chat turn can start work in.
const MaxChatWorkStarts = 4

type chatWorkStart struct {
	project      history.AssistantProject
	instructions string
}

// chatWorkStarts collects start_work calls of one turn. Tool calls may run
// concurrently, so it is locked.
type chatWorkStarts struct {
	mu       sync.Mutex
	projects []history.AssistantProject
	starts   []chatWorkStart
}

func (s *chatWorkStarts) request(project, instructions string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	project, instructions = strings.TrimSpace(project), strings.TrimSpace(instructions)
	if instructions == "" || len(instructions) > MaxInstruction {
		return errors.New("provide non-empty task instructions within the length limit")
	}
	target, ok := s.resolve(project)
	if !ok {
		if len(s.projects) == 0 {
			return errors.New("you have no assigned projects")
		}
		return errors.New("that is not one of your assigned projects; use a name or ID from your project list")
	}
	for _, st := range s.starts {
		if st.project.ID == target.ID {
			return fmt.Errorf("this turn has already requested work in %q", target.Name)
		}
	}
	if len(s.starts) >= MaxChatWorkStarts {
		return fmt.Errorf("this turn has already requested work in %d projects, the maximum", MaxChatWorkStarts)
	}
	s.starts = append(s.starts, chatWorkStart{project: target, instructions: instructions})
	return nil
}

func (s *chatWorkStarts) resolve(project string) (history.AssistantProject, bool) {
	for _, p := range s.projects {
		if p.ID == project || p.Name == project {
			return p, true
		}
	}
	return history.AssistantProject{}, false
}

func (s *chatWorkStarts) list() []chatWorkStart {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]chatWorkStart(nil), s.starts...)
}

// launchAssistantChatWork starts each requested assignment after the chat
// turn released its writer: an in-process handoff, as for project chats.
// Projects have distinct checkouts, so their assignments run concurrently.
func (rt *Runtime) launchAssistantChatWork(ctx context.Context, assistantID string, source Accepted, starts []chatWorkStart, opt AgentRunOptions) error {
	var mu sync.Mutex
	observe := func(e Event) {
		if opt.Observe == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		opt.Observe(e)
	}
	errs := make([]error, len(starts))
	var wg sync.WaitGroup
	for i, st := range starts {
		wg.Go(func() {
			if err := rt.runAssistantChatWork(ctx, assistantID, source, st, opt, observe); err != nil {
				errs[i] = fmt.Errorf("work in %q: %w", st.project.Name, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (rt *Runtime) runAssistantChatWork(ctx context.Context, assistantID string, source Accepted, st chatWorkStart, opt AgentRunOptions, observe func(Event)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	workID := "chat-" + source.RunID + "-" + st.project.ID
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	err = store.RecordAssistantChatWork(ctx, assistantID, source.RunID, st.project.ID, st.project.Workspace, workID)
	_ = store.Close()
	if err != nil {
		return err
	}
	options := rt.opt
	options.Workspace = st.project.Workspace
	var accepted *Accepted
	_, result, err := New(options).AssignWork(ctx, st.project.ID, assistantID, st.instructions, AgentRunOptions{
		ID: workID, Model: opt.Model, Questions: opt.Questions, questionOrigin: source.ConversationID,
		Observe: func(e Event) {
			if e.Kind == EventAccepted && e.ParentRunID == "" && accepted == nil {
				accepted = e.Accepted
				observe(Event{Kind: EventProjectSessionStarted, RunID: source.RunID, Accepted: e.Accepted, Project: st.project.Name})
			} else if e.isActivity() {
				observe(e)
			}
		},
	})
	outcome := result.Outcome
	if outcome != inference.OutcomeCancelled && (err != nil || outcome != inference.OutcomeCompleted) {
		outcome = inference.OutcomeFailed
	}
	if accepted != nil {
		observe(Event{Kind: EventProjectSessionEnded, RunID: source.RunID, Accepted: accepted, SessionOutcome: outcome, Project: st.project.Name})
	}
	var workErr error
	if err != nil {
		workErr = err
	} else if result.Outcome != inference.OutcomeCompleted {
		workErr = fmt.Errorf("ended with outcome %s", result.Outcome)
	}
	if accepted == nil || outcome == inference.OutcomeCancelled {
		return workErr
	}
	reportErr := rt.reportSession(ctx, source.RunID, opt.Model, Request{
		Conversation: source.ConversationID, NextTurn: true, assistantChatID: assistantID, projectSessionReplyTo: accepted.RunID,
		Prompt: sessionReplyPrompt(assistantChatReplyIntro, st.project.Name, outcome, result.FinalReply),
	})
	if reportErr != nil {
		return errors.Join(workErr, fmt.Errorf("could not report it in the assistant chat: %w", reportErr))
	}
	return workErr
}
