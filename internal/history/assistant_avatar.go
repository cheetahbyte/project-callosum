package history

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// AssistantAvatar is an assistant's chosen look. The runtime validates it.
type AssistantAvatar struct {
	Shape, Material, Color string
}

// SetAssistantAvatar saves the look of an active assistant.
func (s *Store) SetAssistantAvatar(ctx context.Context, assistantID string, a AssistantAvatar) error {
	return s.writeTx(ctx, "set assistant avatar", func(q *sqldb.Queries, _ int64) error {
		if _, err := getActiveAssistant(ctx, q, assistantID); err != nil {
			return err
		}
		return q.UpsertAssistantAvatar(ctx, sqldb.UpsertAssistantAvatarParams{
			AssistantID: assistantID, Shape: a.Shape, Material: a.Material, Color: a.Color,
		})
	})
}

// AssistantAvatars returns every chosen look by assistant ID.
func (s *Store) AssistantAvatars(ctx context.Context) (map[string]AssistantAvatar, error) {
	rows, err := s.q.ListAssistantAvatars(ctx)
	if err != nil {
		return nil, storageError("read assistant avatars", err)
	}
	out := make(map[string]AssistantAvatar, len(rows))
	for _, r := range rows {
		out[r.AssistantID] = AssistantAvatar{Shape: r.Shape, Material: r.Material, Color: r.Color}
	}
	return out, nil
}
