package history

import (
	"context"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

type ThreadPrompt struct {
	Summary
	FirstPrompt    string
	Name           string
	AssignmentID   string
	GeneratedTitle string
}

// SaveConversationTitle keeps display text separate from the original launch receipt.
func (s *Store) SaveConversationTitle(ctx context.Context, id, title string) error {
	return s.writeTx(ctx, "save conversation title", func(q *sqldb.Queries, _ int64) error {
		return q.SaveConversationTitle(ctx, sqldb.SaveConversationTitleParams{ConversationID: id, Title: title})
	})
}

func (s *Store) ListConversationWorkspaces(ctx context.Context) ([]string, error) {
	workspaces, err := s.q.ListConversationWorkspaces(ctx)
	if err != nil {
		return nil, storageError("list conversation workspaces", err)
	}
	return workspaces, nil
}

func (s *Store) ListThreadPrompts(ctx context.Context, workspace string) ([]ThreadPrompt, error) {
	rows, err := s.q.ListThreadPrompts(ctx, workspace)
	if err != nil {
		return nil, storageError("list threads", err)
	}
	out := make([]ThreadPrompt, len(rows))
	for i, r := range rows {
		out[i] = ThreadPrompt{
			Summary:        Summary{ID: r.ID, State: turnOutcome(r.Outcome, r.Disposition), Updated: time.Unix(0, r.UpdatedAt)},
			FirstPrompt:    r.FirstPrompt,
			Name:           r.Name,
			AssignmentID:   r.AssignmentID,
			GeneratedTitle: r.GeneratedTitle,
		}
	}
	return out, nil
}
