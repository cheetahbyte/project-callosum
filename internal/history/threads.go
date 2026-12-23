package history

import (
	"context"
	"time"
)

// ThreadPrompt holds the title source and latest status of a thread.
type ThreadPrompt struct {
	Summary
	FirstPrompt  string
	Name         string
	AssignmentID string
}

// ListConversationWorkspaces returns the distinct workspace paths that have at
// least one saved conversation.
func (s *Store) ListConversationWorkspaces(ctx context.Context) ([]string, error) {
	workspaces, err := s.q.ListConversationWorkspaces(ctx)
	if err != nil {
		return nil, storageError("list conversation workspaces", err)
	}
	return workspaces, nil
}

// ListThreadPrompts returns the title source and status of each thread in
// workspace, without loading its turns or their context snapshots.
func (s *Store) ListThreadPrompts(ctx context.Context, workspace string) ([]ThreadPrompt, error) {
	rows, err := s.q.ListThreadPrompts(ctx, workspace)
	if err != nil {
		return nil, storageError("list threads", err)
	}
	out := make([]ThreadPrompt, len(rows))
	for i, r := range rows {
		out[i] = ThreadPrompt{
			Summary:      Summary{ID: r.ID, State: turnOutcome(r.Outcome, r.Disposition), Updated: time.Unix(0, r.UpdatedAt)},
			FirstPrompt:  r.FirstPrompt,
			Name:         r.Name,
			AssignmentID: r.AssignmentID,
		}
	}
	return out, nil
}
