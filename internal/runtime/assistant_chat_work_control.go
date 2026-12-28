package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// assistantCodingOwners holds only live turns started by assistant coordination
// in this process. History supplies scoping; this map confers no authority.
var assistantCodingOwners sync.Map

type codingOwnerKey struct{ data, run string }

type codingContinuation struct {
	work         history.AssistantChatWork
	run, message string
}

type codingChatControl struct {
	rt        *Runtime
	assistant string
	mu        sync.Mutex
	pending   []codingContinuation
}

type codingStatus struct {
	Conversation string `json:"conversation_id"`
	Project      string `json:"project"`
	Run          string `json:"run_id,omitempty"`
	Outcome      string `json:"outcome,omitempty"`
	Name         string `json:"name,omitempty"`
	codingProgress
}

func (c *codingChatControl) call(ctx context.Context, req inference.SessionControl) (string, error) {
	store, err := c.rt.openStore(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	projects, err := store.AssistantProjects(ctx, c.assistant)
	if err != nil {
		return "", err
	}
	allowed := make(map[string]bool, len(projects))
	for _, project := range projects {
		allowed[project.ID] = true
	}
	works, err := store.AssistantChatWorks(ctx, c.assistant)
	if err != nil {
		return "", err
	}
	list := make([]codingStatus, 0)
	for i := len(works) - 1; i >= 0; i-- {
		w := works[i]
		if !allowed[w.ProjectID] {
			continue
		}
		if req.Action == "list" {
			name, err := store.AssistantCodingChatName(ctx, w)
			if err != nil {
				return "", err
			}
			list = append(list, codingStatus{Conversation: w.ConversationID, Project: w.ProjectName, Name: name})
			if len(list) == 20 {
				break
			}
		} else if w.ConversationID == req.Conversation {
			return c.control(ctx, store, w, req)
		}
	}
	if req.Action == "list" {
		return codingStatusJSON(list)
	}
	return "", errors.New("that is not a linked coding chat in one of your assigned projects")
}

func (c *codingChatControl) control(ctx context.Context, store *history.Store, w history.AssistantChatWork, req inference.SessionControl) (string, error) {
	live, err := store.LiveRun(ctx, w.Workspace, w.ConversationID)
	if err != nil {
		return "", err
	}
	message := strings.TrimSpace(req.Message)
	switch req.Action {
	case "status":
		if live != "" {
			progress, err := store.RunProgress(ctx, live)
			if err != nil {
				return "", err
			}
			return codingStatusJSON(codingStatus{
				Conversation: w.ConversationID, Project: w.ProjectName, Run: live, Outcome: "running", codingProgress: activeProgress(progress),
			})
		}
		_, turns, err := store.Transcript(ctx, w.Workspace, w.ConversationID)
		if err != nil {
			return "", err
		}
		if len(turns) == 0 {
			return "", errors.New("the coding chat has no saved turn")
		}
		last := turns[len(turns)-1]
		progress, err := store.RunProgress(ctx, last.RunID)
		if err != nil {
			return "", err
		}
		return codingStatusJSON(codingStatus{
			Conversation: w.ConversationID, Project: w.ProjectName, Run: last.RunID, Outcome: last.Outcome, codingProgress: endedProgress(last, progress),
		})
	case "steer", "interrupt":
		return c.controlLive(ctx, w, req, live, message)
	case "continue":
		return c.queueContinuation(ctx, store, w, live, message)
	default:
		return "", errors.New("choose list, status, steer, interrupt, or continue")
	}
}

func (c *codingChatControl) controlLive(ctx context.Context, w history.AssistantChatWork, req inference.SessionControl, live, message string) (string, error) {
	if live == "" || live != req.Run {
		return "", errors.New("that run is not the coding chat's live turn; check status")
	}
	if req.Action == "steer" {
		if !validText(message, MaxInstruction) {
			return "", errors.New("provide a non-empty steering message")
		}
		options := c.rt.opt
		options.Workspace = w.Workspace
		if _, err := New(options).Steer(ctx, live, message, ""); err != nil {
			return "", err
		}
		return "Steering saved for that run.", nil
	}
	owner, _ := assistantCodingOwners.Load(codingOwnerKey{c.rt.opt.DataDir, live})
	cancel, ok := owner.(context.CancelFunc)
	if !ok {
		return "", errors.New("this process does not own that run; interrupt it from its originating client")
	}
	cancel()
	return "Interrupt requested for that run.", nil
}

func (c *codingChatControl) queueContinuation(ctx context.Context, store *history.Store, w history.AssistantChatWork, live, message string) (string, error) {
	if live != "" {
		return "", errors.New("the coding chat is running; steer it instead")
	}
	if !validText(message, MaxInstruction) {
		return "", errors.New("provide a non-empty continuation message")
	}
	_, turns, err := store.Transcript(ctx, w.Workspace, w.ConversationID)
	if err != nil {
		return "", err
	}
	if len(turns) == 0 {
		return "", errors.New("the coding chat has no saved turn")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, existing := range c.pending {
		if existing.work.ConversationID == w.ConversationID {
			return "", errors.New("already requested a continuation for that coding chat")
		}
	}
	if len(c.pending) >= MaxChatWorkStarts {
		return "", errors.New("this turn has reached the continuation limit")
	}
	c.pending = append(c.pending, codingContinuation{w, turns[len(turns)-1].RunID, message})
	return "Continuation requested. It has not started yet.", nil
}

func codingStatusJSON(value any) (string, error) {
	b, err := json.Marshal(value)
	return string(b), err
}

func (c *codingChatControl) continueWork(ctx context.Context, source Accepted, next codingContinuation, opt AgentRunOptions, observe func(Event)) error {
	options := c.rt.opt
	options.Workspace = next.work.Workspace
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var accepted *Accepted
	model := opt.Model
	// Keep the caller's connection, not its choice for the main chat.
	model.Upstream, model.Model, model.Effort = "", "", ""
	result, err := New(options).Run(workCtx, Request{
		Prompt: next.message, Model: model, Conversation: next.work.ConversationID,
		NextTurn: true, ExpectedRunID: next.run, assistantProfileID: c.assistant,
		questionRoute: questionRoute{opt.Questions, source.ConversationID, c.assistant, next.work.ProjectName},
	}, func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" {
			accepted = e.Accepted
			assistantCodingOwners.Store(codingOwnerKey{c.rt.opt.DataDir, accepted.RunID}, cancel)
			observe(Event{Kind: EventProjectSessionStarted, RunID: source.RunID, Accepted: accepted, Project: next.work.ProjectName})
		} else if e.isActivity() {
			observe(e)
		}
	})
	if accepted == nil {
		return err
	}
	assistantCodingOwners.Delete(codingOwnerKey{c.rt.opt.DataDir, accepted.RunID})
	outcome := codingOutcome(result, err)
	observe(Event{Kind: EventProjectSessionEnded, RunID: source.RunID, Accepted: accepted, SessionOutcome: outcome, Project: next.work.ProjectName})
	if ctx.Err() != nil {
		return err
	}
	report := c.rt.reportAssistantCodingChat(ctx, c.assistant, source, *accepted, next.work.ProjectName, "", outcome, result, opt.Model)
	return errors.Join(err, report)
}

func (rt *Runtime) reportAssistantCodingChat(ctx context.Context, assistant string, source, work Accepted, project, name string, outcome inference.Outcome, result inference.Result, model inference.Config) error {
	if err := rt.reportSession(ctx, source.RunID, model, Request{
		Conversation: source.ConversationID, NextTurn: true, assistantChatID: assistant, projectSessionReplyTo: work.RunID,
		Prompt: sessionReplyPrompt(assistantChatReplyIntro, project, work.ConversationID, name, outcome, result),
	}); err != nil {
		return fmt.Errorf("could not report it in the assistant chat: %w", err)
	}
	return nil
}

func codingOutcome(result inference.Result, err error) inference.Outcome {
	outcome := result.Outcome
	if outcome != inference.OutcomeCancelled && (err != nil || outcome != inference.OutcomeCompleted) {
		return inference.OutcomeFailed
	}
	return outcome
}
