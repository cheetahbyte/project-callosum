package history

import (
	"context"
	"fmt"
	"time"
)

// FeedbackReport is what a run reports; the store derives its origin.
type FeedbackReport struct{ Kind, Problem, Workaround, Suggestion string }

// Feedback is one journal entry. RootRunID and ParentConversationID are set
// only for a delegated run, the assistant only for attributed work.
type Feedback struct {
	FeedbackReport
	ID                               string
	RecordedAt                       time.Time
	Workspace, ConversationID, RunID string
	RootRunID, ParentConversationID  string
	AssistantID, Assistant           string
	SessionAvailable                 bool
}

const insertFeedback = `
WITH origin AS (
    SELECT r.id AS run_id, r.conversation_id, c.workspace,
           coalesce(d.root_run_id, '') AS root_run_id,
           coalesce(parent.conversation_id, '') AS parent_conversation_id,
           coalesce(d.root_run_id, r.id) AS owner_run_id
    FROM runs r
    JOIN conversations c ON c.id = r.conversation_id
    LEFT JOIN delegations d ON d.child_run_id = r.id
    LEFT JOIN runs parent ON parent.id = d.parent_run_id
    WHERE r.id = ?
), owner AS (
    SELECT r.id AS run_id, r.conversation_id, w.client_request_id
    FROM origin o
    JOIN runs r ON r.id = o.owner_run_id
    LEFT JOIN work_runs w ON w.run_id = r.id
), attributed AS (
    SELECT aw.assistant_id FROM owner o
    JOIN assistant_work aw ON aw.run_id = o.run_id OR aw.request_id = o.client_request_id
    UNION ALL
    SELECT w.assistant_id FROM owner o
    JOIN project_agent_runs receipt ON receipt.run_id = o.run_id OR receipt.request_id = o.client_request_id
    JOIN project_work w ON w.id = receipt.work_id
    UNION ALL
    SELECT chat.assistant_id FROM owner o
    JOIN assistant_chats chat ON chat.conversation_id = o.conversation_id
)
INSERT INTO feedback (id, recorded_at, kind, problem, workaround, suggestion,
                      workspace, conversation_id, run_id, root_run_id, parent_conversation_id, assistant_id)
SELECT ?, ?, ?, ?, ?, ?, workspace, conversation_id, run_id, root_run_id, parent_conversation_id,
       coalesce((SELECT assistant_id FROM attributed LIMIT 1), '')
FROM origin`

const listFeedback = `
SELECT f.id, f.recorded_at, f.kind, f.problem, f.workaround, f.suggestion,
       f.workspace, f.conversation_id, f.run_id, f.root_run_id, f.parent_conversation_id,
       f.assistant_id, coalesce(a.name, ''),
       EXISTS (SELECT 1 FROM runs r JOIN conversations c ON c.id = r.conversation_id
               WHERE r.id = f.run_id AND c.id = f.conversation_id)
FROM feedback f
LEFT JOIN assistants a ON a.id = f.assistant_id
WHERE ?1 = '' OR f.workspace = ?1
ORDER BY f.seq DESC`

// RecordFeedback appends a report of run. Unlike work history, a failed
// write does not fail the store, because the run must be able to continue.
func (s *Store) RecordFeedback(ctx context.Context, run string, r FeedbackReport) error {
	const op = "record feedback"
	if err := s.poisoned(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storageError(op, err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, insertFeedback, run, s.newID(), s.now().UnixNano(), r.Kind, r.Problem, r.Workaround, r.Suggestion)
	if err != nil {
		return storageError(op, err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("history: %s: %w", op, ErrRunNotFound)
	}
	if err := tx.Commit(); err != nil {
		return storageError(op, err)
	}
	return nil
}

// ListFeedback returns the entries of workspace, or all when it is empty,
// newest first.
func (s *Store) ListFeedback(ctx context.Context, workspace string) ([]Feedback, error) {
	const op = "read feedback"
	rows, err := s.db.QueryContext(ctx, listFeedback, workspace)
	if err != nil {
		return nil, storageError(op, err)
	}
	defer func() { _ = rows.Close() }()
	var out []Feedback
	for rows.Next() {
		var f Feedback
		var at int64
		if err := rows.Scan(&f.ID, &at, &f.Kind, &f.Problem, &f.Workaround, &f.Suggestion,
			&f.Workspace, &f.ConversationID, &f.RunID, &f.RootRunID, &f.ParentConversationID,
			&f.AssistantID, &f.Assistant, &f.SessionAvailable); err != nil {
			return nil, storageError(op, err)
		}
		f.RecordedAt = time.Unix(0, at)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, storageError(op, err)
	}
	return out, nil
}
