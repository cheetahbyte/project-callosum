package history

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type legacyInstall struct {
	dir, ada, bob, ended, vault string
}

// legacyAssistants writes a store as the version before assistant files left
// it: ada has notes in SQLite and in a vault, bob has nothing.
func legacyAssistants(t *testing.T) legacyInstall {
	t.Helper()
	l := legacyInstall{dir: t.TempDir(), vault: t.TempDir(), ada: strings.Repeat("a", 32), bob: strings.Repeat("b", 32), ended: strings.Repeat("e", 32)}
	s, err := openWith(t.Context(), l.dir, migrations[:30])
	must(t, err)
	closeStore(t, s)
	id := func(c string) string { return strings.Repeat(c, 32) }
	note := func(n string, responsibility, text any, at int, forgotten any) stmt {
		return stmt{"INSERT INTO assistant_memory (id,assistant_id,responsibility_id,text,created_at,forgotten_at) VALUES (?,?,?,?,?,?)", []any{id(n), l.ada, responsibility, text, at, forgotten}}
	}
	execClosed(t, l.dir,
		stmt{"INSERT INTO assistants (id,name,created_at) VALUES (?,'ada \"the\" 1st',1),(?,'bob',2)", []any{l.ada, l.bob}},
		stmt{"INSERT INTO assistant_profiles (assistant_id,instructions,skills) VALUES (?,?,'[\"review\"]')", []any{l.ada, "\n Keep whitespace.\n"}},
		stmt{"INSERT INTO assistant_responsibilities (id,assistant_id,workspace,objective,created_at,ended_at) VALUES (?,?,'/ws','water\nthe plants',3,9)", []any{l.ended, l.ada}},
		stmt{"INSERT INTO memory_root (singleton,path,identity) VALUES (1,?,'1:1')", []any{l.vault}},
		note("1", nil, "from sqlite", 10, nil),
		note("2", nil, nil, 11, nil),
		note("3", l.ended, nil, 5, nil),
		note("4", nil, nil, 12, 13),
	)
	for path, text := range map[string]string{
		filepath.Join(l.ada, id("2")+".md"):                              "from the vault\n",
		filepath.Join(l.ada, "responsibilities", l.ended, id("3")+".md"): "the fern needs less",
	} {
		full := filepath.Join(l.vault, path)
		must(t, os.MkdirAll(filepath.Dir(full), 0o700))
		must(t, os.WriteFile(full, []byte(text), 0o600))
	}
	return l
}

// oldAssistant adds an assistant to a store from before assistant files.
func oldAssistant(t *testing.T, s *Store, name string) Assistant {
	t.Helper()
	a := Assistant{ID: randomID(), Name: name}
	_, err := s.db.ExecContext(t.Context(), `INSERT INTO assistants (id, name, created_at) VALUES (?, ?, 1)`, a.ID, name)
	must(t, err)
	return a
}

const migratedMemory = "from sqlite\n\nfrom the vault\n\n## water the plants (/ws)\n\nthe fern needs less\n"

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: the caller supplies a synthetic test path
	must(t, err)
	return string(b)
}

func TestMigrateAssistantFilesMovesInstructionsAndActiveNotes(t *testing.T) {
	ctx, l := t.Context(), legacyAssistants(t)
	s := open(t, l.dir)
	if _, err := s.AssistantProfile(ctx, l.ada); !errors.Is(err, ErrAssistantFilesLegacy) {
		t.Fatalf("profile before migration: %v", err)
	}
	if n, err := s.MigrateAssistantFiles(ctx); n != 2 || err != nil {
		t.Fatalf("migration = %d, %v", n, err)
	}
	if n, err := s.MigrateAssistantFiles(ctx); n != 0 || err != nil {
		t.Fatalf("repeat = %d, %v", n, err)
	}
	p, err := s.AssistantProfile(ctx, l.ada)
	must(t, err)
	if p.Instructions != "\n Keep whitespace.\n" || len(p.Skills) != 1 || p.Skills[0] != "review" {
		t.Errorf("profile = %+v", p)
	}
	v, err := s.ViewAssistant(ctx, l.ada)
	must(t, err)
	if v.Memory != migratedMemory {
		t.Errorf("memory = %q, want %q", v.Memory, migratedMemory)
	}
	var left int
	must(t, s.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM assistant_memory WHERE text IS NOT NULL) + (SELECT count(*) FROM assistant_profiles WHERE instructions != '')").Scan(&left))
	if left != 0 {
		t.Errorf("SQLite still holds %d texts", left)
	}
	if got := readFile(t, filepath.Join(l.vault, l.ada, strings.Repeat("2", 32)+".md")); got != "from the vault\n" {
		t.Errorf("the original note changed: %q", got)
	}
}

func TestMigrateAssistantFilesNeverOverwritesAndDoesNotHoldBackOthers(t *testing.T) {
	ctx, l := t.Context(), legacyAssistants(t)
	home := filepath.Join(l.dir, AssistantDir, l.ada)
	memory := filepath.Join(home, memoryFile)
	must(t, os.MkdirAll(home, 0o700))
	must(t, os.WriteFile(memory, []byte("user content"), 0o600))
	s := open(t, l.dir)
	n, err := s.MigrateAssistantFiles(ctx)
	if n != 1 || !errors.Is(err, ErrAssistantFileConflict) || !strings.Contains(err.Error(), memory) || strings.Contains(err.Error(), "user content") {
		t.Fatalf("conflict = %d, %v", n, err)
	}
	if got := readFile(t, memory); got != "user content" {
		t.Fatalf("the user's file changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(home, soulFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file was written despite the conflict: %v", err)
	}
	if _, err := s.AssistantProfile(ctx, l.bob); err != nil {
		t.Fatalf("bob was held back: %v", err)
	}
	must(t, os.Remove(memory))
	if n, err := s.MigrateAssistantFiles(ctx); n != 1 || err != nil || readFile(t, memory) != migratedMemory {
		t.Fatalf("retry = %d, %v", n, err)
	}
}

func TestMigrateAssistantFilesResumesAfterAnInterruptedCommit(t *testing.T) {
	ctx, l := t.Context(), legacyAssistants(t)
	s := open(t, l.dir)
	s.fault = func(string) error { return errors.New("synthetic commit failure") }
	if n, err := s.MigrateAssistantFiles(ctx); n != 0 || !errors.Is(err, ErrStorage) {
		t.Fatalf("interrupted = %d, %v", n, err)
	}
	closeStore(t, s)
	s = open(t, l.dir)
	if n, err := s.MigrateAssistantFiles(ctx); n != 2 || err != nil {
		t.Fatalf("resumed = %d, %v", n, err)
	}
	v, err := s.ViewAssistant(ctx, l.ada)
	must(t, err)
	if v.Memory != migratedMemory {
		t.Fatalf("memory = %q", v.Memory)
	}
}

func TestMigrateAssistantFilesKeepsTheOldStorageWhenANoteIsMissing(t *testing.T) {
	ctx, l := t.Context(), legacyAssistants(t)
	must(t, os.Remove(filepath.Join(l.vault, l.ada, strings.Repeat("2", 32)+".md")))
	s := open(t, l.dir)
	if n, err := s.MigrateAssistantFiles(ctx); n != 1 || !errors.Is(err, ErrAssistantFile) {
		t.Fatalf("migration = %d, %v", n, err)
	}
	if _, err := s.AssistantProfile(ctx, l.ada); !errors.Is(err, ErrAssistantFilesLegacy) {
		t.Fatalf("ada switched over without her note: %v", err)
	}
}

func TestParseSoulReadsCrumbleAndHandWrittenHeaders(t *testing.T) {
	for _, tc := range []struct{ name, text, description, body string }{
		{"formatted", formatSoul("a: \"b\"", "x <y> # z", "body\n"), "x <y> # z", "body\n"},
		{"plain", "---\nversion: 1\nname: Sage\ndescription: A garden: journal # note\n---\n\nKeep dates.\n", "A garden: journal", "\nKeep dates.\n"},
		{"windows", "---\r\nversion: 1\r\nname: Sage\r\ndescription: \"\"\r\n---\r\nBody\r\n---\r\n", "", "Body\r\n---\r\n"},
		{"single quoted", "---\nname: 'S'\ndescription: 'it''s'\nversion: 1\n---\n", "it's", ""},
	} {
		got, err := parseSoul(tc.text)
		if err != nil || got.description != tc.description || got.body != tc.body || got.header+got.body != tc.text {
			t.Errorf("%s: %+v, %v", tc.name, got, err)
		}
	}
	for _, bad := range []string{"", "text", "---\nversion: 1\nname: a\ndescription: b\n", "---\nversion: 2\nname: a\ndescription: b\n---\n",
		"---\nversion: 1\nname: a\ndescription: >\n  folded\n---\n", "---\nversion: 1\nname: a\nname: b\ndescription: c\n---\n"} {
		if _, err := parseSoul(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
