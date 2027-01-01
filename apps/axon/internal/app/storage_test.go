package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

func writeTestLog(t *testing.T, root, cwd string) *session.Log {
	t.Helper()
	l := session.Create(root, cwd, "")
	m := core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "hi"}}}
	if err := l.Append(session.Entry{Kind: session.KindMessage, Message: &m}); err != nil {
		t.Fatal(err)
	}
	return l
}

func TestIsolatedResumeConfinement(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	cwd := t.TempDir()
	root, outside := t.TempDir(), t.TempDir()
	inside := writeTestLog(t, root, cwd)
	foreign := writeTestLog(t, outside, cwd)

	for _, resume := range []string{inside.Path(), inside.ID(), "last"} {
		l, resumed, err := openLog(root, cwd, resume, true)
		if err != nil || !resumed || l.ID() != inside.ID() {
			t.Fatalf("resume %q inside root: %v", resume, err)
		}
	}
	reject := func(name, root, resume string) {
		t.Helper()
		if _, _, err := openLog(root, cwd, resume, true); err == nil {
			t.Errorf("%s: resumed outside storage root", name)
		}
	}
	reject("foreign path", root, foreign.Path())
	reject("foreign id", root, foreign.ID())
	rel, err := filepath.Rel(filepath.Join(root, "sessions"), foreign.Path())
	if err != nil {
		t.Fatal(err)
	}
	reject("dot-dot path", root, filepath.Join(root, "sessions", rel))

	// A symlinked log file inside the root points at the foreign log.
	linkRoot := t.TempDir()
	dir := filepath.Dir(session.Create(linkRoot, cwd, "").Path())
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, filepath.Base(foreign.Path()))
	if err := os.Symlink(foreign.Path(), link); err != nil {
		t.Fatal(err)
	}
	reject("symlinked file by path", linkRoot, link)
	reject("symlinked file by id", linkRoot, foreign.ID())
	reject("symlinked file by last", linkRoot, "last")

	// The session directory of cwd is itself a symlink to foreign storage.
	dirRoot := t.TempDir()
	dir = filepath.Dir(session.Create(dirRoot, cwd, "").Path())
	if err := os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(foreign.Path()), dir); err != nil {
		t.Fatal(err)
	}
	reject("symlinked directory by id", dirRoot, foreign.ID())
	reject("symlinked directory by last", dirRoot, "last")
	reject("symlinked directory by path", dirRoot, filepath.Join(dir, filepath.Base(foreign.Path())))
	if _, _, err := openLog(dirRoot, cwd, "", true); err == nil {
		t.Error("new log created through a symlinked directory")
	}

	// A header ID that names another directory would move the blob store.
	data, err := os.ReadFile(inside.Path())
	if err != nil {
		t.Fatal(err)
	}
	forged := filepath.Join(filepath.Dir(inside.Path()), "forged.jsonl")
	if err := os.WriteFile(forged, []byte(strings.Replace(string(data), `"id":"`+inside.ID()+`"`, `"id":"../escape"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	reject("forged header id", root, forged)
}
