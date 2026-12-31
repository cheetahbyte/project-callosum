package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestAssistantEventRulesStayInTheirCheckout(t *testing.T) {
	workspace(t)
	assistantOK(t, "create", "ada")
	id := field(t, assistantOK(t, "assign", "ada", "Check failed builds"), "responsibility=")
	var created runtime.EventRule
	out := assistantOK(t, "on-event", "--source", "job", "--source", "ci", "--kind", "build.failed", "--subject", "main", id)
	if err := json.Unmarshal([]byte(out), &created); err != nil || created.ID == "" || created.Subject != "main" || created.ResponsibilityID != id || !slices.Equal(created.Sources, []string{"ci", "job"}) {
		t.Fatalf("created: %s %v", out, err)
	}
	if got := assistantOK(t, "event-rules"); !strings.Contains(got, created.ID) {
		t.Fatalf("rules after reopen: %s", got)
	}
	if got := assistantOK(t, "events"); strings.TrimSpace(got) != "[]" {
		t.Fatalf("unexpected deliveries: %s", got)
	}
	t.Run("other checkout", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if got := assistantOK(t, "event-rules"); strings.TrimSpace(got) != "[]" {
			t.Fatalf("wrong scope: %s", got)
		}
		if _, _, code := assistantRun(t, "remove-event-rule", created.ID); code == 0 {
			t.Fatal("removed another workspace's rule")
		}
	})
	assistantOK(t, "remove-event-rule", created.ID)
	if got := assistantOK(t, "event-rules"); strings.TrimSpace(got) != "[]" {
		t.Fatalf("rules after removal: %s", got)
	}
}

func TestAssistantEventListenerRequiresExplicitRegistration(t *testing.T) {
	workspace(t)
	for _, args := range [][]string{{"listen-events"}, {"listen-events", "--listen", "127.0.0.1:0"}, {"listen-events", "--sources-stdin"}, {"listen-events", "--secret", "private-value"}, {"events", "--source", "private-value"}, {"watch-build"}} {
		out, diag, status := assistantRun(t, args...)
		if status != 2 || out != "" || strings.Contains(diag, "private-value") || !strings.Contains(diag, "Usage: callosum assistant "+args[0]) {
			t.Errorf("misuse %q: code %d, out %.60q, diag %.60q", args, status, out, diag)
		}
	}
}
