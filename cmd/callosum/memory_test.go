package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAssistantMarkdownOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	root := filepath.Join(t.TempDir(), "Example vault", "Callosum")
	t.Setenv("CALLOSUM_MEMORY_DIR", root)
	t.Setenv("SOMA_TOKEN", "")
	assistant := field(t, assistantOK(t, "create", "ada"), "assistant=")
	id := field(t, assistantOK(t, "remember", "ada", "First draft"), "memory=")
	path := strings.TrimSuffix(assistantOK(t, "memory-path", id), "\n")
	want := filepath.Join(root, assistant, id+".md")
	if path != want {
		t.Fatalf("note path = %q, want %q", path, want)
	}
	if err := os.WriteFile(path, []byte("Prefer **Fish**"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := assistantOK(t, "migrate-memory"); got != "migrated=0\n" {
		t.Fatalf("migration of new note: %q", got)
	}
	status := assistantOK(t, "status", "ada")
	wantParts(t, status, "Prefer **Fish**")
	if strings.Contains(status, "First draft") {
		t.Fatal("stale memory after edit")
	}
	assistantOK(t, "forget", id)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("after forget: %v", err)
	}
	if out, _, code := assistantRun(t, "memory-path", id); code == 0 || out != "" {
		t.Fatal("forgotten note still resolves")
	}
}
