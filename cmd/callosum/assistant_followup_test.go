package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantAskContinuesByName(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(i int, _ wire.Request) string {
		return answer([]string{"original", "the alternative"}[i], "")
	})
	gateway.setenv(t)
	assistantOK(t, "create", "ada")
	id := field(t, assistantOK(t, "assign", "ada", "review changes"), "responsibility=")
	_, initial, code := assistantRun(t, "trigger", id)
	if code != 0 {
		t.Fatalf("trigger: %d %q", code, initial)
	}
	out, diag, code := assistantRun(t, "ask", "ada", "What else could we do?")
	if code != 0 || out != "the alternative" {
		t.Fatalf("ask: %d %q %q", code, out, diag)
	}
	match := assistantOK(t, "find", "--assistant", "ada", "the alternative")
	wantParts(t, match, "conversation="+field(t, initial, "conversation="), "responsibility="+id)
	assistantOK(t, "assign", "ada", "review builds")
	if _, _, code = assistantRun(t, "ask", "ada", "What now?"); code == 0 || len(gateway.requests()) != 2 {
		t.Fatal("an ambiguous follow-up must not start work")
	}
}

func TestAssistantFollowUpCommandUsesTheSameConversation(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(i int, _ wire.Request) string {
		return answer([]string{"original", "followed up"}[i], "")
	})
	gateway.setenv(t)
	assistantOK(t, "create", "ada")
	id := field(t, assistantOK(t, "assign", "ada", "triage issues"), "responsibility=")
	_, triggerDiag, code := assistantRun(t, "trigger", id)
	if code != 0 {
		t.Fatalf("trigger: %d %q", code, triggerDiag)
	}
	conv := field(t, triggerDiag, "conversation=")
	out, diag, code := assistantRun(t, "followup", "--request-id", "operator-1", id, "What changed?")
	if code != 0 || out != "followed up" {
		t.Fatalf("follow-up: %d %q %q", code, out, diag)
	}
	wantParts(t, diag, "conversation="+conv, "responsibility="+id, "outcome=completed")
	match := assistantOK(t, "find", "--assistant", "ada", "followed up")
	wantParts(t, match, "conversation="+conv, "responsibility="+id, "answer_match=true")
	if strings.Contains(match, "followed up") {
		t.Fatal("search exposed the answer")
	}
	if reqs := gateway.requests(); len(reqs) != 2 || !strings.Contains(lastText(reqs[1]), "What changed?") {
		t.Fatalf("follow-up requests = %d", len(reqs))
	}
}
