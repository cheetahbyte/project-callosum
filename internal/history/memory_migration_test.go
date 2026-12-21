package history

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func legacyMemory(t *testing.T, dir string) (string, [3]string) {
	t.Helper()
	s, err := openWith(t.Context(), dir, migrations[:14])
	must(t, err)
	// Seed the pre-archive schema without using current assistant queries.
	assistantID := strings.Repeat("a", 32)
	_, err = s.db.ExecContext(t.Context(), `INSERT INTO assistants (id, name, created_at) VALUES (?, 'legacy', 1)`, assistantID)
	must(t, err)
	closeStore(t, s)
	ids := [3]string{strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)}
	execClosed(t, dir,
		stmt{"INSERT INTO assistant_memory (id,assistant_id,text,created_at) VALUES (?,?,?,?)", []any{ids[0], assistantID, "first original", 11}},
		stmt{"INSERT INTO assistant_memory (id,assistant_id,text,created_at) VALUES (?,?,?,?)", []any{ids[1], assistantID, "second original", 12}},
		stmt{"INSERT INTO assistant_memory (id,assistant_id,created_at,forgotten_at) VALUES (?,?,?,?)", []any{ids[2], assistantID, 13, 14}},
	)
	return assistantID, ids
}

func TestMigrateMemoryPreservesConflictsAndResumesAfterCommitFailure(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	assistantID, ids := legacyMemory(t, dir)
	s := open(t, dir)
	scope := filepath.Join(dir, "memory", assistantID)
	first := filepath.Join(scope, ids[0]+".md")
	second := filepath.Join(scope, ids[1]+".md")
	inspectLegacy := func() {
		t.Helper()
		view, err := s.ViewAssistant(ctx, assistantID)
		must(t, err)
		if len(view.Memory) != 3 || view.Memory[0].Text != "first original" || view.Memory[1].Text != "second original" || !view.Memory[2].Forgotten() {
			t.Fatalf("legacy memory: %+v", view.Memory)
		}
		if _, err := s.MemoryPath(ctx, ids[0]); !errors.Is(err, ErrMemoryUnavailable) {
			t.Fatalf("legacy path: %v", err)
		}
	}
	inspectLegacy()
	if _, err := os.Stat(scope); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read exported legacy memory: %v", err)
	}
	must(t, os.MkdirAll(scope, 0o700))
	must(t, os.WriteFile(second, []byte("user content"), 0o600))
	if n, err := s.MigrateMemory(ctx); n != 0 || !errors.Is(err, ErrMemoryMigrationConflict) || strings.Contains(err.Error(), "user content") || strings.Contains(err.Error(), "original") {
		t.Fatalf("conflicting migration = %d, %v", n, err)
	}
	inspectLegacy()
	if _, err := os.Stat(first); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("migration published despite known conflict: %v", err)
	}
	data := readTestNote(t, second)
	if string(data) != "user content" {
		t.Fatalf("conflict changed: %q", data)
	}
	must(t, os.Rename(second, second+".user"))
	s.fault = func(op string) error {
		if op == "migrate memory" {
			return errors.New("synthetic commit failure")
		}
		return nil
	}
	if n, err := s.MigrateMemory(ctx); n != 0 || !errors.Is(err, ErrStorage) {
		t.Fatalf("interrupted migration = %d, %v", n, err)
	}
	inspectLegacy()
	data = readTestNote(t, first)
	if string(data) != "first original" {
		t.Fatalf("interrupted export = %q", data)
	}
	closeStore(t, s)
	s = open(t, dir)
	if n, err := s.MigrateMemory(ctx); n != 2 || err != nil {
		t.Fatalf("retry = %d, %v", n, err)
	}
	if n, err := s.MigrateMemory(ctx); n != 0 || err != nil {
		t.Fatalf("repeat = %d, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(scope, ids[2]+".md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tombstone exported: %v", err)
	}
	path, err := s.MemoryPath(ctx, ids[0])
	must(t, err)
	if path != first {
		t.Fatalf("migrated path = %q, want %q", path, first)
	}
	must(t, os.WriteFile(first, []byte("edited after migration"), 0o600))
	view, err := s.ViewAssistant(ctx, assistantID)
	must(t, err)
	entry := view.Memory[0]
	if entry.ID != ids[0] || !entry.CreatedAt.Equal(time.Unix(0, 11)) || entry.Text != "edited after migration" {
		t.Fatalf("migrated memory: %+v", entry)
	}
	must(t, os.Remove(first))
	if _, err := s.ViewAssistant(ctx, assistantID); !errors.Is(err, ErrMemoryUnavailable) {
		t.Fatalf("missing migrated file: %v", err)
	}
}
