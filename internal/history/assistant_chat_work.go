package history

import (
	"context"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// ErrAssistantChatSource refuses work whose source is not a completed turn of the assistant's chat.
var ErrAssistantChatSource = errors.New("the source turn is not a completed turn of this assistant's chat")

// AssistantProject is an active project association with the checkout that hosts its work.
type AssistantProject struct {
	ID, Name, Workspace string
}

// AssistantChatWork is an assignment that a main-conversation turn started.
type AssistantChatWork struct {
	SourceRunID, ProjectID, ProjectName, Workspace, ConversationID, RunID, Outcome string
}

// AssistantProjects lists an active assistant's current projects that have a checkout.
func (s *Store) AssistantProjects(ctx context.Context, assistantID string) ([]AssistantProject, error) {
	if _, err := getActiveAssistant(ctx, s.q, assistantID); err != nil {
		if r, ok := errors.AsType[*refusal](err); ok {
			return nil, r.err
		}
		return nil, storageError("read assistant", err)
	}
	rows, err := s.q.ListAssistantProjects(ctx, assistantID)
	if err != nil {
		return nil, storageError("read assistant projects", err)
	}
	out := make([]AssistantProject, len(rows))
	for i, r := range rows {
		out[i] = AssistantProject{ID: r.ID, Name: r.Name, Workspace: r.Workspace}
	}
	return out, nil
}

// RecordAssistantChatWork links workID to its source chat turn before the
// assignment is admitted. Recording the same link again is a no-op.
func (s *Store) RecordAssistantChatWork(ctx context.Context, assistantID, sourceRunID, projectID, workspace, workID string) error {
	return s.writeTx(ctx, "record assistant chat work", func(q *sqldb.Queries, _ int64) error {
		if _, err := getActiveAssistant(ctx, q, assistantID); err != nil {
			return err
		}
		ok, err := q.AssistantChatSourceRun(ctx, sqldb.AssistantChatSourceRunParams{AssistantID: assistantID, RunID: sourceRunID})
		if err != nil {
			return err
		}
		if !ok {
			return refuse(ErrAssistantChatSource)
		}
		if _, err = activeAgent(ctx, q, projectID, assistantID); err != nil {
			return err
		}
		_, err = q.InsertAssistantChatWork(ctx, sqldb.InsertAssistantChatWorkParams{
			WorkID: workID, SourceRunID: sourceRunID, AssistantID: assistantID, ProjectID: projectID, Workspace: workspace,
		})
		return err
	})
}

// AssistantChatWorks returns the accepted assignments of the assistant's main
// conversation, oldest source turn first.
func (s *Store) AssistantChatWorks(ctx context.Context, assistantID string) ([]AssistantChatWork, error) {
	rows, err := s.q.AssistantChatWork(ctx, assistantID)
	if err != nil {
		return nil, storageError("read assistant chat work", err)
	}
	out := make([]AssistantChatWork, 0, len(rows))
	for _, r := range rows {
		outcome := projectSessionOutcome(r.Outcome, r.Disposition, false)
		if r.Outcome.String == "not_started" {
			outcome = r.Outcome.String
		}
		if !r.Outcome.Valid && !r.Disposition.Valid {
			live, err := s.live(r.ConversationID)
			if err != nil {
				return nil, err
			}
			current, err := s.q.RunOutcome(ctx, r.RunID)
			if err != nil {
				return nil, storageError("read assistant chat work outcome", err)
			}
			if len(current) == 1 {
				outcome = projectSessionOutcome(current[0].Outcome, current[0].Disposition, live)
			}
		}
		out = append(out, AssistantChatWork{
			SourceRunID: r.SourceRunID, ProjectID: r.ProjectID, ProjectName: r.ProjectName, Workspace: r.Workspace,
			ConversationID: r.ConversationID, RunID: r.RunID, Outcome: outcome,
		})
	}
	return out, nil
}

// ContinuationPlan commits with the report so a failed turn can never schedule work.
type ContinuationPlan = sqldb.ScheduleAssistantContinuationParams

// ClaimContinuation excludes a racing launch until the run is recorded or refused.
func (s *Store) ClaimContinuation(ctx context.Context, owner, report string) (func(), error) {
	lock, err := lockTry(s.root, "turns/continuation-"+report+".lock")
	if errors.Is(err, ErrConflict) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	release := releaseLock(lock)
	rows, err := s.PendingContinuations(ctx, owner, report)
	if err != nil || len(rows) == 0 {
		release()
		return nil, err
	}
	return release, nil
}

// PendingContinuations returns only follow-ups with no accepted run.
func (s *Store) PendingContinuations(ctx context.Context, owner, report string) ([]sqldb.PendingAssistantContinuationsRow, error) {
	return s.q.PendingAssistantContinuations(ctx, sqldb.PendingAssistantContinuationsParams{OwnerWorkspace: owner, Report: report})
}

// StopContinuation leaves accepted work untouched if another owner won admission.
func (s *Store) StopContinuation(ctx context.Context, report string) error {
	return s.writeTx(ctx, "stop pending continuation", func(q *sqldb.Queries, _ int64) error {
		return q.StopAssistantContinuation(ctx, report)
	})
}

// AssistantCodingChatName returns the saved display name of an already resolved
// assistant coding chat. Legacy assignments may have no saved name.
func (s *Store) AssistantCodingChatName(ctx context.Context, work AssistantChatWork) (string, error) {
	settings, err := readConversationSettings(ctx, s.q, work.ConversationID)
	if err != nil {
		return "", storageError("read assistant coding chat name", err)
	}
	return settings.Name, nil
}
