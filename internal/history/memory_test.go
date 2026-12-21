package history

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Tests pass only paths under t.TempDir to this fixture reader.
func readTestNote(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: the caller supplies a synthetic test note path
	must(t, err)
	return b
}

func TestMemoryRootIsPinnedAcrossOpens(t *testing.T) {
	ctx, dir, vault := t.Context(), t.TempDir(), filepath.Join(t.TempDir(), "vault", "callosum")
	if s, err := OpenWithMemory(ctx, dir, "relative"); !errors.Is(err, ErrInvalid) {
		if s != nil {
			closeStore(t, s)
		}
		t.Fatalf("relative root: %v", err)
	}
	s, err := OpenWithMemory(ctx, dir, vault)
	must(t, err)
	if _, statErr := os.Stat(vault); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("unneeded root was created: %v", statErr)
	}
	a, err := s.CreateAssistant(ctx, "scribe")
	must(t, err)
	m, err := s.Remember(ctx, "", a.ID, "", "original")
	must(t, err)
	path := filepath.Join(vault, a.ID, m.ID+".md")
	got, err := s.MemoryPath(ctx, m.ID)
	must(t, err)
	if got != path {
		t.Fatalf("path = %q, want %q", got, path)
	}
	closeStore(t, s)
	wrongRoot := filepath.Join(t.TempDir(), "elsewhere")
	if other, openErr := OpenWithMemory(ctx, dir, wrongRoot); !errors.Is(openErr, ErrMemoryRoot) {
		if other != nil {
			closeStore(t, other)
		}
		t.Fatalf("wrong root: %v", openErr)
	}
	if _, statErr := os.Stat(wrongRoot); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("wrong root was created: %v", statErr)
	}
	s, err = OpenWithMemory(ctx, dir, vault)
	must(t, err)
	defer closeStore(t, s)
	must(t, os.Rename(vault, vault+"-original"))
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte("not the note"), 0o600))
	if _, err := s.ViewAssistant(ctx, a.ID); !errors.Is(err, ErrMemoryRoot) {
		t.Fatalf("replaced root: %v", err)
	}
}

func TestMemoryReadsOnlyRegisteredNotesInScope(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := open(t, dir)
	a, err := s.CreateAssistant(ctx, "scribe")
	must(t, err)
	other, err := s.CreateAssistant(ctx, "other")
	must(t, err)
	r, err := s.Assign(ctx, a.ID, "/workspace", "write")
	must(t, err)
	rOther, err := s.Assign(ctx, a.ID, "/workspace", "review")
	must(t, err)
	for _, ids := range [][2]string{{a.ID, rOther.ID}, {other.ID, ""}} {
		m, rememberErr := s.Remember(ctx, "/workspace", ids[0], ids[1], "out of scope")
		must(t, rememberErr)
		path, pathErr := s.MemoryPath(ctx, m.ID)
		must(t, pathErr)
		must(t, os.WriteFile(path, []byte(strings.Repeat("x", maxMemoryText+1)), 0o600))
	}
	own, err := s.Remember(ctx, "", a.ID, "", "assistant")
	must(t, err)
	ownPath, err := s.MemoryPath(ctx, own.ID)
	must(t, err)
	must(t, os.WriteFile(ownPath, []byte("assistant edited"), 0o600))
	must(t, os.WriteFile(filepath.Join(filepath.Dir(ownPath), "other.md"), []byte("unregistered"), 0o600))
	local, err := s.Remember(ctx, "/workspace", a.ID, r.ID, "responsibility")
	must(t, err)
	p, err := s.CreateProject(ctx, "/workspace", "book")
	must(t, err)
	_, err = s.AddProjectAgent(ctx, p.ID, a.ID)
	must(t, err)
	b, err := s.BeginAssignment(ctx, "/workspace", p.ID, a.ID, "assignment", "assignment-request")
	must(t, err)
	if len(b.Memory) != 1 || b.Memory[0].Text != "assistant edited" {
		t.Fatalf("project memory: %+v", b.Memory)
	}
	w, err := s.BeginAssistantWork(ctx, "/workspace", r.ID, "trigger", "request")
	must(t, err)
	if len(w.Memory) != 2 || w.Memory[0].Text != "assistant edited" || w.Memory[1].ID != local.ID {
		t.Fatalf("trigger memory: %+v", w.Memory)
	}
}

func TestMemoryPathStillFindsOversizeNoteForRepair(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	a, err := s.CreateAssistant(ctx, "scribe")
	must(t, err)
	oversized := strings.Repeat("é", 2049)
	if _, rememberErr := s.Remember(ctx, "", a.ID, "", oversized); !errors.Is(rememberErr, ErrInvalid) {
		t.Fatalf("oversize remember: %v", rememberErr)
	}
	m, err := s.Remember(ctx, "", a.ID, "", strings.Repeat("é", 2048))
	must(t, err)
	path, err := s.MemoryPath(ctx, m.ID)
	must(t, err)
	must(t, os.WriteFile(path, []byte(oversized), 0o600))
	if _, readErr := s.ViewAssistant(ctx, a.ID); !errors.Is(readErr, ErrMemoryUnavailable) {
		t.Fatalf("oversize read: %v", readErr)
	}
	if got, pathErr := s.MemoryPath(ctx, m.ID); pathErr != nil || got != path {
		t.Fatalf("path for repair = %q, %v", got, pathErr)
	}
}

func TestMemoryRejectsUnsafeNotesAndForgetsManagedBytes(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := open(t, dir)
	a, err := s.CreateAssistant(ctx, "scribe")
	must(t, err)
	m, err := s.Remember(ctx, "", a.ID, "", "memory to forget")
	must(t, err)
	path, err := s.MemoryPath(ctx, m.ID)
	must(t, err)
	unrelated := filepath.Join(t.TempDir(), "unrelated.md")
	must(t, os.WriteFile(unrelated, []byte("unrelated"), 0o600))
	must(t, os.Remove(path))
	for _, link := range []func(string, string) error{os.Symlink, os.Link} {
		must(t, link(unrelated, path))
		if _, readErr := s.ViewAssistant(ctx, a.ID); !errors.Is(readErr, ErrMemoryUnavailable) {
			t.Fatalf("unsafe note was readable: %v", readErr)
		}
		if _, pathErr := s.MemoryPath(ctx, m.ID); !errors.Is(pathErr, ErrMemoryUnavailable) {
			t.Fatalf("unsafe note had a path: %v", pathErr)
		}
		if _, forgetErr := s.Forget(ctx, m.ID); !errors.Is(forgetErr, ErrMemoryUnavailable) {
			t.Fatalf("unsafe note was forgotten: %v", forgetErr)
		}
		if data := readTestNote(t, unrelated); string(data) != "unrelated" {
			t.Fatalf("unrelated note changed: %q", data)
		}
		must(t, os.Remove(path))
	}
	// An unsafe intermediate directory must also be rejected, even though
	// the outside file itself is regular and has the expected basename.
	parent := filepath.Dir(path)
	outside := filepath.Dir(unrelated)
	other := filepath.Join(outside, filepath.Base(path))
	must(t, os.WriteFile(other, []byte("outside"), 0o600))
	must(t, os.Remove(parent))
	must(t, os.Symlink(outside, parent))
	if _, readErr := s.ViewAssistant(ctx, a.ID); !errors.Is(readErr, ErrMemoryUnavailable) {
		t.Fatalf("linked directory read: %v", readErr)
	}
	if _, forgetErr := s.Forget(ctx, m.ID); !errors.Is(forgetErr, ErrMemoryUnavailable) {
		t.Fatalf("linked directory forgotten: %v", forgetErr)
	}
	if data := readTestNote(t, other); string(data) != "outside" {
		t.Fatalf("outside note changed: %q", data)
	}
	must(t, os.Remove(parent))
	must(t, os.Mkdir(parent, 0o700))
	must(t, os.WriteFile(path, []byte("edited memory to forget"), 0o600))
	tombstone, err := s.Forget(ctx, m.ID)
	must(t, err)
	if !tombstone.Forgotten() || tombstone.Text != "" {
		t.Fatalf("forget: %+v", tombstone)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("forgotten file remained: %v", statErr)
	}
	closeStore(t, s)
	s = open(t, dir)
	v, err := s.ViewAssistant(ctx, a.ID)
	must(t, err)
	if len(v.Memory) != 1 || !v.Memory[0].ForgottenAt.Equal(tombstone.ForgottenAt) || v.Memory[0].Text != "" {
		t.Fatalf("restart: %+v", v.Memory)
	}
	if _, pathErr := s.MemoryPath(ctx, m.ID); !errors.Is(pathErr, ErrMemoryNotFound) {
		t.Fatalf("forgotten path: %v", pathErr)
	}
}

func TestRememberUsesEditableMarkdown(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s := open(t, dir)
	a, err := s.CreateAssistant(ctx, "scribe")
	must(t, err)
	r, err := s.Assign(ctx, a.ID, "/workspace", "write")
	must(t, err)
	m, err := s.Remember(ctx, "/workspace", a.ID, r.ID, "# Saved\n\nbody\n")
	must(t, err)
	path := filepath.Join(dir, "memory", a.ID, "responsibilities", r.ID, m.ID+".md")
	b := readTestNote(t, path)
	if string(b) != m.Text {
		t.Fatalf("file = %q, want %q", b, m.Text)
	}
	for _, name := range []string{filepath.Join(dir, "memory"), filepath.Dir(filepath.Dir(filepath.Dir(path))), filepath.Dir(filepath.Dir(path)), filepath.Dir(path), path} {
		info, statErr := os.Stat(name)
		must(t, statErr)
		if info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s is not private: %s", name, info.Mode())
		}
	}
	must(t, os.WriteFile(path, []byte("edited\n"), 0o600))
	v, err := s.ViewAssistant(ctx, a.ID)
	must(t, err)
	if got := v.Responsibilities[0].Memory[0]; got.Text != "edited\n" || !got.CreatedAt.Equal(m.CreatedAt) {
		t.Fatalf("edited entry = %+v", got)
	}
	brief, err := s.BeginAssistantWork(ctx, "/workspace", r.ID, "trigger", "request")
	must(t, err)
	if len(brief.Memory) != 1 || brief.Memory[0].Text != "edited\n" {
		t.Fatalf("brief memory = %+v", brief.Memory)
	}
}
