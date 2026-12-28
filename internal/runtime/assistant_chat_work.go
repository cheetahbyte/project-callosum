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

// MaxChatWorkStarts bounds the conversations a coordination turn can start.
const MaxChatWorkStarts = 4

type chatWorkStart struct {
	project history.AssistantProject
	start   inference.SessionStart
}

// chatWorkStarts collects start_work calls of one turn. Tool calls may run
// concurrently, so it is locked.
type chatWorkStarts struct {
	mu       sync.Mutex
	projects []history.AssistantProject
	starts   []chatWorkStart
}

func (s *chatWorkStarts) request(start inference.SessionStart) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validateSessionStart(&start); err != nil {
		return err
	}
	target, ok := s.resolve(strings.TrimSpace(start.Project))
	if !ok {
		if len(s.projects) == 0 {
			return errors.New("you have no assigned projects")
		}
		return errors.New("that is not one of your assigned projects; use a name or ID from your project list")
	}
	for _, st := range s.starts {
		if st.project.ID == target.ID && (!st.start.Worktree || !start.Worktree) {
			return fmt.Errorf("this turn has already requested work in %q; all parallel chats in one project need separate worktrees", target.Name)
		}
	}
	if len(s.starts) >= MaxChatWorkStarts {
		return fmt.Errorf("this turn has already requested %d project chats, the maximum", MaxChatWorkStarts)
	}
	s.starts = append(s.starts, chatWorkStart{project: target, start: start})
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
// Starts on distinct checkouts run concurrently.
func (rt *Runtime) launchAssistantChatWork(ctx context.Context, assistantID string, source Accepted, starts []chatWorkStart, control *codingChatControl, opt AgentRunOptions) error {
	var mu sync.Mutex
	observe := func(e Event) {
		if opt.Observe == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		opt.Observe(e)
	}
	errs := make([]error, len(starts)+len(control.pending))
	var wg sync.WaitGroup
	for i, st := range starts {
		wg.Go(func() {
			if err := rt.runAssistantChatWork(ctx, assistantID, source, st, i, opt, observe); err != nil {
				errs[i] = fmt.Errorf("work in %q: %w", st.project.Name, err)
			}
		})
	}
	for i, next := range control.pending {
		wg.Go(func() { errs[len(starts)+i] = control.continueWork(ctx, source, next, opt, observe) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

func (rt *Runtime) runAssistantChatWork(ctx context.Context, assistantID string, source Accepted, st chatWorkStart, index int, opt AgentRunOptions, observe func(Event)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	workID := "chat-" + source.RunID + "-" + st.project.ID
	if st.start.Worktree {
		workID = fmt.Sprintf("%s-w%d", workID, index)
	}
	options := rt.opt
	options.Workspace = st.project.Workspace
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var accepted *Accepted
	work := sessionRunOptions(st.start, opt.Model)
	work.Questions, work.questionOrigin = opt.Questions, source.ConversationID
	work.ID = workID
	work.beforeAssignment = func(ctx context.Context, workspace string) error {
		store, err := rt.openStore(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = store.Close() }()
		return store.RecordAssistantChatWork(ctx, assistantID, source.RunID, st.project.ID, workspace, workID)
	}
	work.Observe = func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" && accepted == nil {
			accepted = e.Accepted
			assistantCodingOwners.Store(codingOwnerKey{rt.opt.DataDir, accepted.RunID}, cancel)
			observe(Event{Kind: EventProjectSessionStarted, RunID: source.RunID, Accepted: e.Accepted, Project: st.project.Name})
		} else if e.isActivity() {
			observe(e)
		}
	}
	_, result, err := New(options).AssignWork(workCtx, st.project.ID, assistantID, st.start.Instructions, work)
	outcome := codingOutcome(result, err)
	if accepted != nil {
		assistantCodingOwners.Delete(codingOwnerKey{rt.opt.DataDir, accepted.RunID})
		observe(Event{Kind: EventProjectSessionEnded, RunID: source.RunID, Accepted: accepted, SessionOutcome: outcome, Project: st.project.Name})
	}
	var workErr error
	if err != nil {
		workErr = err
	} else if result.Outcome != inference.OutcomeCompleted {
		workErr = fmt.Errorf("ended with outcome %s", result.Outcome)
	}
	if accepted == nil || ctx.Err() != nil {
		return workErr
	}
	chain := outcomeChain{rt: rt, assistant: assistantID, source: source, opt: opt, observe: observe}
	return chain.report(ctx, *accepted, st.project.Name, st.start.Name, result, workErr)
}
