package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// AssistantProfile is the current instructions and ordered skill names of an assistant.
type AssistantProfile struct {
	Instructions string   `json:"instructions"`
	Skills       []string `json:"skills"`
}

// AssistantProfile reads current settings for an active assistant by ID.
func (s *Store) AssistantProfile(ctx context.Context, id string) (AssistantProfile, error) {
	row, err := s.q.GetAssistantProfile(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return AssistantProfile{}, ErrAssistantNotFound
	case err != nil:
		return AssistantProfile{}, storageError("read assistant profile", err)
	case row.ArchivedAt.Valid:
		return AssistantProfile{}, ErrAssistantArchived
	}
	p := AssistantProfile{Instructions: row.Instructions.String, Skills: []string{}}
	if row.Skills.Valid {
		if err := json.Unmarshal([]byte(row.Skills.String), &p.Skills); err != nil {
			return AssistantProfile{}, storageError("read assistant profile skills", err)
		}
	}
	return p, nil
}

// SetAssistantProfile replaces the current settings of an active assistant
// by ID. The active check and update serialize with archival.
func (s *Store) SetAssistantProfile(ctx context.Context, id string, p AssistantProfile) error {
	if p.Skills == nil {
		p.Skills = []string{}
	}
	selected, err := json.Marshal(p.Skills)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, "save assistant profile", func(q *sqldb.Queries, _ int64) error {
		if _, err := getActiveAssistant(ctx, q, id); err != nil {
			return err
		}
		return q.UpsertAssistantProfile(ctx, sqldb.UpsertAssistantProfileParams{
			AssistantID: id, Instructions: p.Instructions, Skills: string(selected),
		})
	})
}
