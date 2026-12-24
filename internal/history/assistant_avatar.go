package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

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

const (
	// AvatarFile is the optional editable design in the assistant workspace.
	AvatarFile         = "avatar.json"
	avatarSnapshot     = ".avatar.last-valid.json"
	maxAvatarFileBytes = 32 << 10
)

// ReadAvatarFile reads the live design without following links.
func (s *Store) ReadAvatarFile(id string) (string, error) {
	return s.readAvatarFile(id, AvatarFile)
}

// ReadAvatarSnapshot reads the recovery design without following links.
func (s *Store) ReadAvatarSnapshot(id string) (string, error) {
	return s.readAvatarFile(id, avatarSnapshot)
}

func (s *Store) readAvatarFile(id, name string) (string, error) {
	dir, err := s.assistantRoot(id, false)
	if err != nil {
		return "", s.fileError(id, name, err)
	}
	defer func() { _ = dir.Close() }()
	text, err := readRegular(dir, name, maxAvatarFileBytes)
	if err != nil {
		return "", s.fileError(id, name, err)
	}
	return text, nil
}

// SaveAvatarFile atomically replaces the live design of an active assistant.
// definition has already been validated by the runtime.
func (s *Store) SaveAvatarFile(ctx context.Context, id, definition string) error {
	return s.writeTx(ctx, "save avatar file", func(q *sqldb.Queries, _ int64) error {
		if _, err := getActiveAssistant(ctx, q, id); err != nil {
			return err
		}
		dir, err := s.assistantRoot(id, true)
		if err != nil {
			return refuse(s.fileError(id, AvatarFile, err))
		}
		defer func() { _ = dir.Close() }()
		if err := writeWhole(dir, AvatarFile, definition, true); err != nil {
			return refuse(s.fileError(id, AvatarFile, err))
		}
		// The primary write has succeeded even if the derived snapshot cannot be saved.
		_ = writeWhole(dir, avatarSnapshot, definition, true)
		return nil
	})
}

// SeedAvatarFile migrates an older look without replacing anything already on disk.
func (s *Store) SeedAvatarFile(id, definition string) error {
	dir, err := s.assistantRoot(id, true)
	if err != nil {
		return s.fileError(id, AvatarFile, err)
	}
	defer func() { _ = dir.Close() }()
	if err := writeWhole(dir, AvatarFile, definition, false); err != nil {
		return s.fileError(id, AvatarFile, err)
	}
	return nil
}

// CacheAvatarFile remembers a validated definition for recovery. A slower reader
// must not overwrite the snapshot after another reader has seen a newer edit.
func (s *Store) CacheAvatarFile(ctx context.Context, id, definition string) error {
	return s.writeTx(ctx, "cache avatar file", func(_ *sqldb.Queries, _ int64) error {
		dir, err := s.assistantRoot(id, false)
		if err != nil {
			return refuse(s.fileError(id, avatarSnapshot, err))
		}
		defer func() { _ = dir.Close() }()
		if current, err := readRegular(dir, AvatarFile, maxAvatarFileBytes); err != nil || current != definition {
			return nil
		}
		if err := writeWhole(dir, avatarSnapshot, definition, true); err != nil {
			return refuse(s.fileError(id, avatarSnapshot, err))
		}
		return nil
	})
}

// LegacyAvatar returns the SQLite design from before avatar files. New designs
// never update this row; it is only a migration source.
func (s *Store) LegacyAvatar(ctx context.Context, id string) (AssistantAvatar, bool, error) {
	r, err := s.q.LegacyAssistantAvatar(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return AssistantAvatar{}, false, nil
	}
	if err != nil {
		return AssistantAvatar{}, false, storageError("read legacy assistant avatar", err)
	}
	a := AssistantAvatar{Shape: r.Shape, Material: r.Material, Color: r.Color}
	if r.CustomDefinition.Valid {
		a.Custom = new(CustomAvatar)
		if err := json.Unmarshal([]byte(r.CustomDefinition.String), a.Custom); err != nil {
			return AssistantAvatar{}, false, errors.New("legacy avatar has invalid JSON")
		}
	}
	return a, true, nil
}
