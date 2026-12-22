package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAssistantMemoryFileOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	home := t.TempDir()
	t.Setenv("CALLOSUM_HOME", home)
	t.Setenv("SOMA_TOKEN", "")
	assistant := field(t, assistantOK(t, "create", "ada"), "assistant=")
	path := strings.TrimSuffix(assistantOK(t, "memory-path", "ada"), "\n")
	if want := filepath.Join(home, "assistant-chats", assistant, "MEMORY.md"); path != want {
		t.Fatalf("memory path = %q, want %q", path, want)
	}
	wantParts(t, assistantOK(t, "remember", "ada", "First draft"), "assistant="+assistant, path)
	wantParts(t, assistantOK(t, "status", "ada"), "First draft")
	if err := os.WriteFile(path, []byte("Prefer **Fish**"), 0o600); err != nil {
		t.Fatal(err)
	}
	status := assistantOK(t, "status", "ada")
	wantParts(t, status, "Prefer **Fish**")
	if strings.Contains(status, "First draft") {
		t.Fatal("stale memory after edit")
	}
	if got := assistantOK(t, "migrate-files"); got != "migrated=0\n" {
		t.Fatalf("migration of a new assistant: %q", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	wantParts(t, assistantOK(t, "status", "ada"), "problem=", path)
}
