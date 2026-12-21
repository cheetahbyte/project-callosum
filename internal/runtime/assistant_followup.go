package runtime

import (
	"context"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// Responsibility routing refusals are safe to match with errors.Is.
var (
	ErrResponsibilityNoConversation    = history.ErrResponsibilityNoConversation
	ErrResponsibilityAmbiguous         = history.ErrResponsibilityAmbiguous
	ErrResponsibilityTargetChanged     = history.ErrResponsibilityTargetChanged
	ErrResponsibilityOwnershipConflict = history.ErrResponsibilityOwnershipConflict
)

// ResponsibilityFollowUpOptions chooses a model configuration and observes
// the new run using the same rules as Run.
type ResponsibilityFollowUpOptions struct {
	Model inference.Config
	// RequestID deduplicates a resend of the same responsibility, prompt and model choice.
	RequestID string
	Observe   func(Event)
}

// FollowUpResponsibility continues the latest accepted conversation started
// for the exact responsibility ID in this workspace. It never starts a
// different conversation or converts the message to a side question or steering.
// As with Run, ctx must have a deadline.
func (rt *Runtime) FollowUpResponsibility(ctx context.Context, id, prompt string, opt ResponsibilityFollowUpOptions) (AssistantWork, inference.Result, error) {
	if opt.RequestID != "" && !ValidRequestID(opt.RequestID) {
		return AssistantWork{}, inference.Result{}, &inference.InputError{Field: "request", Message: "the request ID is invalid"}
	}
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	defer func() { _ = store.Close() }()
	if opt.RequestID != "" {
		b := history.Binding{Workspace: workspace, Endpoint: opt.Model.Endpoint}
		o := history.Options{ClientRequest: opt.RequestID, ModelChoice: requestModelChoice(opt.Model)}
		if replayErr := store.AssistantFollowUpReplay(ctx, b, id, prompt, o); replayErr != nil {
			if dup, ok := errors.AsType[*history.DuplicateError](replayErr); ok {
				return rt.duplicateTrigger(ctx, store, dup.RunID)
			}
			return AssistantWork{}, inference.Result{}, replayErr
		}
	}
	route, err := store.AssistantFollowUpTarget(ctx, workspace, id)
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	live, err := store.LiveRun(ctx, workspace, route.ConversationID)
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	if live != "" {
		return AssistantWork{}, inference.Result{}, &RefusalError{Reason: RefusedConversationLive, Conversation: route.ConversationID, RunID: live}
	}
	var work AssistantWork
	result, err := rt.Run(ctx, Request{
		Conversation: route.ConversationID, NextTurn: true, Prompt: prompt, Model: opt.Model, RequestID: opt.RequestID, assistantRoute: &route,
	}, func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" {
			work = AssistantWork{ID: e.RunID, RunID: e.RunID, ConversationID: route.ConversationID, ResponsibilityID: id}
		}
		if opt.Observe != nil {
			opt.Observe(e)
		}
	})
	if dup, ok := errors.AsType[*RefusalError](err); ok && dup.Reason == RefusedDuplicate {
		work = AssistantWork{ID: dup.RunID, RunID: dup.RunID, ConversationID: dup.ConversationID, ResponsibilityID: id, Outcome: dup.Outcome}
	}
	if work.ID != "" {
		read, cancel := rt.bounded(ctx)
		defer cancel()
		saved, readErr := store.AssistantWork(read, work.ID)
		if readErr == nil {
			work = saved
		}
	}
	return work, result, err
}
