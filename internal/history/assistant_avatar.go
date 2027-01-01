package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

type AssistantAvatar struct {
	Shape, Material, Color string
	Custom                 *CustomAvatar
}

type CustomAvatar struct {
	Version int        `json:"version,omitzero"`
	ID      string     `json:"id,omitzero"`
	Name    string     `json:"name"`
	Body    AvatarBody `json:"body"`
	Eyes    AvatarEyes `json:"eyes"`
	*AvatarDetails
}

type AvatarDetails struct {
	Palette  map[string]string `json:"palette,omitzero"`
	Features []AvatarFeature   `json:"features,omitzero"`
	Mouth    *AvatarMouth      `json:"mouth,omitzero"`
}

type AvatarFeature struct {
	ID    string   `json:"id"`
	Path  string   `json:"path"`
	Fill  string   `json:"fill"`
	Raise *float64 `json:"raise,omitzero"`
}

type AvatarMouth struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Width float64 `json:"width"`
}

type AvatarBody struct {
	Path string `json:"path"`
}

type AvatarEyes struct {
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Spacing float64 `json:"spacing"`
	Scale   float64 `json:"scale"`
}

const (
	AvatarFile         = "avatar.json"
	avatarSnapshot     = ".avatar.last-valid.json"
	maxAvatarFileBytes = 32 << 10
)

func (s *Store) ReadAvatarFile(id string) (string, error) {
	return s.readAvatarFile(id, AvatarFile)
}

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
		_ = writeWhole(dir, avatarSnapshot, definition, true)
		return nil
	})
}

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
