package history

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// AssistantFinalAnswer reads an exact, durably attributed run in workspace.
// A unique match carries its conversation ID, but only a completed answer
// within maxBytes is returned. No transcript or tool payload is loaded.
func (s *Store) AssistantFinalAnswer(ctx context.Context, workspace, runID string, maxBytes int64) (conversationID, answer string, err error) {
	rows, err := s.q.AssistantFinalAnswer(ctx, sqldb.AssistantFinalAnswerParams{Workspace: workspace, RunID: runID, MaxBytes: maxBytes})
	if err != nil {
		return "", "", storageError("read assistant final answer", err)
	}
	if len(rows) != 1 {
		return "", "", nil
	}
	return rows[0].ConversationID, rows[0].FinalAnswer, nil
}
