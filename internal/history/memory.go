package history

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

const (
	maxMemoryText         = 4096
	markdownMemoryVersion = 15
)

var (
	// ErrMemoryMigrationConflict means a legacy note could not be exported without conflicting with existing data.
	ErrMemoryMigrationConflict = errors.New("memory migration conflict; resolve the file conflict and retry")
	// ErrMemoryRoot reports a moved, replaced, unsafe, or differently configured root.
	ErrMemoryRoot = errors.New("memory directory differs from the original or is inaccessible; restore the original directory and configuration")
	// ErrMemoryUnavailable reports a registered note that cannot be used safely.
	ErrMemoryUnavailable = errors.New("memory file missing, unsafe, or invalid")
)

func validMemoryMarkdown(text string) bool {
	return len(text) <= maxMemoryText && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func memoryFileError(m Memory, err error) error {
	if errors.Is(err, ErrMemoryRoot) {
		return err
	}
	return fmt.Errorf("history: memory %s: %w", memoryIDForError(m.ID), ErrMemoryUnavailable)
}

func memoryIDForError(id string) string {
	if !isID(id) {
		return "with invalid ID"
	}
	return id
}

func (s *Store) checkMemoryRoot(ctx context.Context) error {
	roots, err := s.q.GetMemoryRoot(ctx)
	if err != nil {
		return storageError("read memory root", err)
	}
	if len(roots) == 0 {
		return nil
	}
	d, err := s.memoryRoot(ctx, s.q, false)
	if err == nil {
		d.close()
	}
	return err
}

// A root is pinned by both its configured path and its filesystem identity.
// A missing pinned root is never recreated and a replacement isn't adopted.
func (s *Store) memoryRoot(ctx context.Context, q *sqldb.Queries, create bool) (memoryDirectory, error) {
	roots, err := q.GetMemoryRoot(ctx)
	if err != nil {
		return memoryDirectory{}, storageError("read memory root", err)
	}
	pinned := len(roots) != 0
	badRoot := fmt.Errorf("history: %w", ErrMemoryRoot)
	if pinned && roots[0].Path != s.memoryDir || !pinned && !create {
		return memoryDirectory{}, badRoot
	}
	d, err := openMemoryDirectory(s.memoryDir, !pinned && create)
	if err != nil {
		return memoryDirectory{}, badRoot
	}
	identity, err := d.identity()
	if err != nil || pinned && roots[0].Identity != identity {
		d.close()
		return memoryDirectory{}, badRoot
	}
	if !pinned {
		if err := q.PinMemoryRoot(ctx, sqldb.PinMemoryRootParams{Path: s.memoryDir, Identity: identity}); err != nil {
			d.close()
			return memoryDirectory{}, storageError("pin memory root", err)
		}
	}
	return d, nil
}

func (s *Store) note(ctx context.Context, q *sqldb.Queries, m Memory, create bool) (memoryDirectory, string, error) {
	if !isID(m.ID) || !isID(m.AssistantID) || m.ResponsibilityID != "" && !isID(m.ResponsibilityID) {
		return memoryDirectory{}, "", memoryFileError(m, nil)
	}
	d, err := s.memoryRoot(ctx, q, create)
	if err != nil {
		return memoryDirectory{}, "", err
	}
	return d.note(m, create)
}

func (s *Store) readMemory(ctx context.Context, q *sqldb.Queries, row sqldb.AssistantMemory) (Memory, error) {
	m := memoryOf(row)
	if m.Forgotten() || row.Text.Valid {
		return m, nil
	}
	d, name, err := s.note(ctx, q, m, false)
	if err != nil {
		return Memory{}, memoryFileError(m, err)
	}
	defer d.close()
	m.Text, err = d.read(name)
	if err != nil {
		return Memory{}, memoryFileError(m, err)
	}
	return m, nil
}

func (s *Store) removeMemory(ctx context.Context, q *sqldb.Queries, m Memory) error {
	d, name, err := s.note(ctx, q, m, false)
	if err == nil {
		defer d.close()
		err = d.remove(name)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return memoryFileError(m, err)
	}
	return nil
}

// MemoryPath returns the absolute path of an active, regular Markdown note.
// A legacy note has no path until migrated, and a tombstone has no active path.
func (s *Store) MemoryPath(ctx context.Context, id string) (string, error) {
	rows, err := s.q.GetMemory(ctx, id)
	if err != nil {
		return "", storageError("find memory path", err)
	}
	if len(rows) == 0 || rows[0].ForgottenAt.Valid {
		return "", fmt.Errorf("history: %w", ErrMemoryNotFound)
	}
	if rows[0].Text.Valid {
		return "", fmt.Errorf("history: migrate memory before requesting its file path: %w", ErrMemoryUnavailable)
	}
	m := memoryOf(rows[0])
	d, name, err := s.note(ctx, s.q, m, false)
	if err != nil {
		return "", memoryFileError(m, err)
	}
	defer d.close()
	if err = d.checkRegular(name); err != nil {
		return "", memoryFileError(m, err)
	}
	if m.ResponsibilityID != "" {
		return filepath.Join(s.memoryDir, m.AssistantID, "responsibilities", m.ResponsibilityID, m.ID+".md"), nil
	}
	return filepath.Join(s.memoryDir, m.AssistantID, m.ID+".md"), nil
}
