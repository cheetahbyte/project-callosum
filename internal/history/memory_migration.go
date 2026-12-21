package history

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// MigrateMemory exports active SQLite notes to Markdown and returns the count
// newly migrated. Existing files are accepted only if their bytes match; they
// are never overwritten. Until the batch commits, all SQLite payloads remain
// authoritative, including on an interrupted export.
func (s *Store) MigrateMemory(ctx context.Context) (int, error) {
	// Pin before publishing anything. A failed or interrupted export must not
	// be retried in a different directory.
	pinErr := s.writeTx(ctx, "pin migration root", func(q *sqldb.Queries, _ int64) error {
		rows, err := q.LegacyMemory(ctx)
		if err != nil || len(rows) == 0 {
			return err
		}
		d, err := s.memoryRoot(ctx, q, true)
		if err != nil {
			return refuse(err)
		}
		d.close()
		return nil
	})
	if pinErr != nil {
		return 0, pinErr
	}
	var count int
	err := s.writeTx(ctx, "migrate memory", func(q *sqldb.Queries, _ int64) error {
		rows, err := q.LegacyMemory(ctx)
		if err != nil || len(rows) == 0 {
			return err
		}
		for _, row := range rows {
			if err := s.exportMemory(ctx, q, memoryOf(row), false); err != nil {
				return refuse(err)
			}
		}
		for _, row := range rows {
			if err := s.exportMemory(ctx, q, memoryOf(row), true); err != nil {
				return refuse(err)
			}
			if err := q.MarkMemoryExported(ctx, row.ID); err != nil {
				return err
			}
		}
		count = len(rows)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

// The first pass finds conflicts without creating note directories or files.
// The second pass publishes only when missing, and verifies even a racing
// creator's file before allowing SQLite to relinquish its copy.
func (s *Store) exportMemory(ctx context.Context, q *sqldb.Queries, m Memory, publish bool) error {
	conflict := fmt.Errorf("history: memory %s: %w", memoryIDForError(m.ID), ErrMemoryMigrationConflict)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("history: %w", err)
	}
	if !validMemoryMarkdown(m.Text) {
		return fmt.Errorf("history: legacy memory %s is not bounded UTF-8 Markdown; SQLite text was retained: %w", memoryIDForError(m.ID), ErrMemoryUnavailable)
	}
	d, name, err := s.note(ctx, q, m, publish)
	if !publish && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if errors.Is(err, ErrMemoryRoot) {
		return err
	}
	if err != nil {
		return conflict
	}
	defer d.close()
	actual, err := d.read(name)
	if errors.Is(err, fs.ErrNotExist) {
		if !publish {
			return nil
		}
		if publishErr := d.publish(name, m.Text); publishErr != nil && !errors.Is(publishErr, fs.ErrExist) {
			return memoryFileError(m, publishErr)
		}
		actual, err = d.read(name)
	}
	if err != nil || actual != m.Text {
		return conflict
	}
	return nil
}
