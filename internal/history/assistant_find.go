package history

import (
	"context"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// AssistantWorkMatch links one recorded work item and run to the fields that
// matched. It carries no objective, answer or transcript text.
type AssistantWorkMatch struct {
	AssistantID, AssistantName, ResponsibilityID string
	WorkID, RunID, ConversationID                string
	StartedAt                                    time.Time
	Outcome                                      string
	ObjectiveMatched, AnswerMatched              bool
}

// FindAssistantWork matches the responsibility objective and user-facing
// answer, not the generated trigger prompt or retained model context.
func (s *Store) FindAssistantWork(ctx context.Context, workspace, query, assistantName string, limit int) ([]AssistantWorkMatch, error) {
	rows, err := s.q.FindAssistantWork(ctx, sqldb.FindAssistantWorkParams{
		Workspace: workspace, Query: query, AssistantName: assistantName, ResultLimit: int64(limit),
	})
	if err != nil {
		return nil, storageError("find assistant work", err)
	}
	out := make([]AssistantWorkMatch, len(rows))
	for i, r := range rows {
		out[i] = AssistantWorkMatch{
			AssistantID: r.AssistantID, AssistantName: r.AssistantName, ResponsibilityID: r.ResponsibilityID,
			WorkID: r.WorkID, RunID: r.RunID, ConversationID: r.ConversationID,
			StartedAt: time.Unix(0, r.StartedAt).UTC(), Outcome: r.Outcome,
			ObjectiveMatched: r.ObjectiveMatched, AnswerMatched: r.AnswerMatched,
		}
	}
	return out, nil
}
