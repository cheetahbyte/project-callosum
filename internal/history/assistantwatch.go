package history

import "context"

// AssistantResult identifies an assistant execution with a recorded outcome.
type AssistantResult struct {
	TriggerID, AssistantID, ResponsibilityID string
	RunID, ConversationID, Outcome           string
}

// WorkspaceAssistantWorkIDs snapshots trigger IDs, including unaccepted and
// unfinished work, without reading any work content.
func (s *Store) WorkspaceAssistantWorkIDs(ctx context.Context, workspace string) ([]string, error) {
	ids, err := s.q.WorkspaceAssistantWorkIDs(ctx, workspace)
	if err != nil {
		return nil, storageError("read assistant watch baseline", err)
	}
	return ids, nil
}

// WorkspaceAssistantResults reads only the metadata of durably settled work.
func (s *Store) WorkspaceAssistantResults(ctx context.Context, workspace string) ([]AssistantResult, error) {
	rows, err := s.q.WorkspaceAssistantResults(ctx, workspace)
	if err != nil {
		return nil, storageError("read assistant results", err)
	}
	results := make([]AssistantResult, len(rows))
	for i, row := range rows {
		results[i] = AssistantResult{
			TriggerID: row.TriggerID, AssistantID: row.AssistantID, ResponsibilityID: row.ResponsibilityID,
			RunID: row.RunID, ConversationID: row.ConversationID, Outcome: turnOutcome(row.Outcome, row.Disposition),
		}
	}
	return results, nil
}
