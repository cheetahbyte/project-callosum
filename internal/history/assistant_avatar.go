package history

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// AssistantAvatar is an assistant's chosen look. The runtime validates it.
type AssistantAvatar struct {
	Shape, Material, Color string
	Custom                 *CustomAvatar
}

// CustomAvatar holds original geometry. ID and Name describe the art, never the assistant.
type CustomAvatar struct {
	Version        int        `json:"version,omitzero"` // 2 for Bot Mascot v2, absent for the original form
	ID             string     `json:"id,omitzero"`      // version 2 only
	Name           string     `json:"name"`
	Body           AvatarBody `json:"body"`
	Eyes           AvatarEyes `json:"eyes"`
	*AvatarDetails            // version 2 only; nil without any of its fields
}

// AvatarDetails are the optional colors and markings of a version 2 avatar.
type AvatarDetails struct {
	Palette  map[string]string `json:"palette,omitzero"`
	Features []AvatarFeature   `json:"features,omitzero"`
	Mouth    *AvatarMouth      `json:"mouth,omitzero"`
}

// AvatarFeature is a shape painted on the body in a palette color, or "body".
type AvatarFeature struct {
	ID    string   `json:"id"`
	Path  string   `json:"path"`
	Fill  string   `json:"fill"`
	Raise *float64 `json:"raise,omitzero"`
}

// AvatarMouth is placed by the midpoint between its corners.
type AvatarMouth struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Width float64 `json:"width"`
}

// AvatarBody is a silhouette on a 100-square canvas.
type AvatarBody struct {
	Path string `json:"path"`
}

// AvatarEyes positions the midpoint of the pair on the same canvas.
type AvatarEyes struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Spacing float64 `json:"spacing"`
	Scale   float64 `json:"scale"`
}

// SetAssistantAvatar saves the look of an active assistant.
func (s *Store) SetAssistantAvatar(ctx context.Context, assistantID string, a AssistantAvatar) error {
	var definition sql.NullString
	if a.Custom != nil {
		data, err := json.Marshal(a.Custom)
		if err != nil {
			return storageError("encode assistant avatar", err)
		}
		definition = sql.NullString{String: string(data), Valid: true}
	}
	return s.writeTx(ctx, "set assistant avatar", func(q *sqldb.Queries, _ int64) error {
		if _, err := getActiveAssistant(ctx, q, assistantID); err != nil {
			return err
		}
		return q.UpsertAssistantAvatar(ctx, sqldb.UpsertAssistantAvatarParams{
			AssistantID: assistantID, Shape: a.Shape, Material: a.Material, Color: a.Color, CustomDefinition: definition,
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
		a := AssistantAvatar{Shape: r.Shape, Material: r.Material, Color: r.Color}
		if r.CustomDefinition.Valid {
			a.Custom = new(CustomAvatar)
			if err := json.Unmarshal([]byte(r.CustomDefinition.String), a.Custom); err != nil {
				return nil, storageError("decode assistant avatar", err)
			}
		}
		out[r.AssistantID] = a
	}
	return out, nil
}
