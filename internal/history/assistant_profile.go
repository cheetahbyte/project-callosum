package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// AssistantProfile is the current description and instructions of an assistant
// from its SOUL.md, and its ordered skill names.
type AssistantProfile struct {
	Description  string   `json:"description"`
	Instructions string   `json:"instructions"`
	Skills       []string `json:"skills"`
	// Revision identifies the saved state. A save that carries one is refused
	// when the profile has changed since; an empty one skips the check.
	Revision string `json:"revision"`
}

// AssistantProfile reads current settings for an active assistant by ID.
func (s *Store) AssistantProfile(ctx context.Context, id string) (AssistantProfile, error) {
	p, _, err := s.loadProfile(ctx, s.q, id)
	if r, ok := errors.AsType[*refusal](err); ok {
		return AssistantProfile{}, r.err
	}
	if err != nil {
		return AssistantProfile{}, storageError("read assistant profile", err)
	}
	return p, nil
}

func (s *Store) loadProfile(ctx context.Context, q *sqldb.Queries, id string) (AssistantProfile, soul, error) {
	row, err := q.GetAssistantProfile(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return AssistantProfile{}, soul{}, refuse(ErrAssistantNotFound)
	case err != nil:
		return AssistantProfile{}, soul{}, err
	case row.ArchivedAt.Valid:
		return AssistantProfile{}, soul{}, refuse(ErrAssistantArchived)
	}
	parsed, text, err := s.readSoul(Assistant{ID: id, Name: row.Name, filesReady: row.FilesReady != 0})
	if err != nil {
		return AssistantProfile{}, soul{}, refuse(err)
	}
	p := AssistantProfile{Description: parsed.description, Instructions: parsed.body, Skills: []string{}}
	if row.Skills.Valid {
		if err = json.Unmarshal([]byte(row.Skills.String), &p.Skills); err != nil {
			return AssistantProfile{}, soul{}, err
		}
	}
	selected, err := json.Marshal(p.Skills)
	if err != nil {
		return AssistantProfile{}, soul{}, err
	}
	sum := sha256.Sum256([]byte(text + "\x00" + string(selected)))
	p.Revision = hex.EncodeToString(sum[:])
	return p, parsed, nil
}

// SetAssistantProfile replaces the instructions and skills of an active
// assistant by ID. The header of SOUL.md, and with it the description, stays
// as the user wrote it.
func (s *Store) SetAssistantProfile(ctx context.Context, id string, p AssistantProfile) error {
	if p.Skills == nil {
		p.Skills = []string{}
	}
	selected, err := json.Marshal(p.Skills)
	if err != nil {
		return err
	}
	return s.writeTx(ctx, "save assistant profile", func(q *sqldb.Queries, _ int64) error {
		current, file, err := s.loadProfile(ctx, q, id)
		if err != nil {
			return err
		}
		if p.Revision != "" && p.Revision != current.Revision {
			return refuse(fmt.Errorf("history: %w", ErrAssistantProfileChanged))
		}
		text := file.header + p.Instructions
		if len(text) > maxSoulBytes {
			return refuse(fmt.Errorf("history: %s would exceed %d bytes: %w", soulFile, maxSoulBytes, ErrInvalid))
		}
		if err := q.UpsertAssistantProfile(ctx, sqldb.UpsertAssistantProfileParams{AssistantID: id, Skills: string(selected)}); err != nil {
			return err
		}
		if p.Instructions == current.Instructions {
			return nil
		}
		if err := s.replaceAssistantFile(id, soulFile, text); err != nil {
			return refuse(err)
		}
		return nil
	})
}
