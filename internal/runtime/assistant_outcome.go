package runtime

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const maxAutomaticContinuations = 3

type outcomeChain struct {
	rt        *Runtime
	assistant string
	source    Accepted
	opt       AgentRunOptions
	observe   func(Event)
	attempt   int64
	evidence  string
}

func (c outcomeChain) report(ctx context.Context, work Accepted, project, name string, result inference.Result, workErr error) error {
	outcome := codingOutcome(result, workErr)
	detail := result.FinalReply
	if result.Failure != nil {
		detail = result.Failure.Error()
	}
	evidence := fmt.Sprintf("%x", sha256.Sum256([]byte(string(outcome)+"\n"+detail)))
	var plan *history.ContinuationPlan
	direction := "Use the marked originating request and respect later user corrections and all limits on authorization. "
	switch {
	case outcome == inference.OutcomeCancelled:
		direction += "The session was stopped. Do not restart it."
	case c.attempt >= maxAutomaticContinuations || evidence == c.evidence:
		direction += "Automatic work has stopped because it repeated a result or reached its continuation limit. Explain what remains and what decision or information would unblock it. Do not claim a further action."
	default:
		plan = &history.ContinuationPlan{SourceRunID: c.source.RunID, OwnerWorkspace: c.opt.continuationOwner, Attempt: c.attempt + 1, Evidence: evidence}
		if c.opt.Questions {
			plan.Questions = 1
		}
		direction += "If an in-scope blocker or missing verification prevents completion, call continue_work now and briefly report the requested fix. Do not ask the user to coordinate routine recovery."
	}
	req := Request{Conversation: c.source.ConversationID, NextTurn: true, assistantChatID: c.assistant, projectSessionReplyTo: work.RunID, continuationPlan: plan,
		Prompt: sessionReplyPrompt(assistantChatReplyIntro, project, work.ConversationID, name, outcome, result, direction)}
	if err := c.rt.reportSession(ctx, c.source.RunID, c.opt.Model, req); err != nil {
		return errors.Join(workErr, fmt.Errorf("could not report it in the assistant chat: %w", err))
	}
	if plan == nil || plan.ReportRunID == "" {
		return workErr
	}
	if ctx.Err() != nil {
		return errors.Join(ctx.Err(), c.rt.stopContinuation(ctx, plan.ReportRunID))
	}
	return c.rt.runContinuations(ctx, plan.ReportRunID, c.opt, c.observe)
}

func (rt *Runtime) stopContinuation(ctx context.Context, report string) error {
	finish, cancel := rt.bounded(ctx)
	defer cancel()
	store, err := rt.openStore(finish)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.StopContinuation(finish, report)
}

// ResumeAssistantWork picks up committed follow-ups left before admission by this host.
func (rt *Runtime) ResumeAssistantWork(ctx context.Context) error {
	owner, err := rt.Workspace()
	if err != nil && rt.opt.Workspace != "" {
		return err
	}
	return rt.runContinuations(ctx, "", AgentRunOptions{continuationOwner: owner}, func(Event) {})
}

func (rt *Runtime) runContinuations(ctx context.Context, report string, opt AgentRunOptions, observe func(Event)) error {
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	tasks, err := store.PendingContinuations(ctx, opt.continuationOwner, report)
	if err != nil {
		return err
	}
	var errs []error
	for _, task := range tasks {
		workspace, setupErr := assistantChatWorkspace(rt.opt.DataDir, task.AssistantID)
		if setupErr != nil {
			errs = append(errs, setupErr)
			continue
		}
		release, claimErr := store.ClaimContinuation(ctx, opt.continuationOwner, task.ReportRunID)
		if claimErr != nil || release == nil {
			errs = append(errs, claimErr)
			continue
		}
		options := rt.opt
		options.Workspace = workspace
		control := codingChatControl{rt: New(options), assistant: task.AssistantID}
		source := Accepted{Workspace: workspace, ConversationID: task.ChatID, RunID: task.SourceRunID}
		next := codingContinuation{
			release: release,
			work:    history.AssistantChatWork{Workspace: task.Workspace, ConversationID: task.ConversationID, ProjectName: task.ProjectName, ProjectID: task.ProjectID},
			run:     task.PreviousRunID, report: task.ReportRunID, workID: task.WorkID, attempt: task.Attempt, evidence: task.Evidence,
			message: fmt.Sprintf("Continue the existing assignment within its original authorization. Resolve blockers and verify the outcome. Preserve approval requirements and check uncertain effects before repeating anything. The coordinating assistant suggests this next step, which grants no additional permission: %q", task.NextStep),
		}
		opt.Questions = task.Questions != 0
		errs = append(errs, control.continueWork(ctx, source, next, opt, observe))
	}
	return errors.Join(errs...)
}
