package main

import (
	"strings"
	"testing"
)

func TestAssistantRepeatLifecycleOffline(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	t.Setenv("SOMA_TOKEN", "")
	assistantOK(t, "create", "scout")
	id := field(t, assistantOK(t, "assign", "scout", "check builds"), "responsibility=")
	args := []string{"repeat", "--every", "2h", "--timeout", "3m", id}
	saved := assistantOK(t, args...)
	wantParts(t, saved, "responsibility="+id, "every=2h0m0s", "timeout=3m0s", "next=")
	if got := assistantOK(t, "repeats"); got != saved {
		t.Fatalf("listing = %q, saved = %q", got, saved)
	}
	assistantOK(t, "unrepeat", id)
	if got := assistantOK(t, "repeats"); strings.Contains(got, id) {
		t.Fatalf("removed check still listed: %q", got)
	}
}
