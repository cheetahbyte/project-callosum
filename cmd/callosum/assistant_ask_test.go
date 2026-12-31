package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAssistantAskPrintsChoicesOnStderrWithoutSendingThePrompt(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(_ int, _ wire.Request) string { return answer("original", "") })
	gateway.setenv(t)
	assistantOK(t, "create", "ada")
	build := field(t, assistantOK(t, "assign", "ada", "triage the build"), "responsibility=")
	releases := field(t, assistantOK(t, "assign", "ada", "triage releases"), "responsibility=")
	if _, diag, code := assistantRun(t, "trigger", build); code != 0 {
		t.Fatalf("trigger: %d %q", code, diag)
	}
	const prompt = "PRIVATE_QUESTION"
	var out, diag strings.Builder
	if code := assistantCommand([]string{"ask", "ada", prompt}, &out, &diag); code != 1 || out.Len() != 0 {
		t.Fatalf("ask: %d %q %q", code, out.String(), diag.String())
	}
	wantParts(t, diag.String(), "multiple active responsibilities", "assistant followup", "responsibility="+build+` objective="triage the build"`, "responsibility="+releases+` objective="triage releases"`)
	if sent := len(gateway.requests()); sent != 1 || strings.Contains(diag.String(), prompt) {
		t.Fatalf("refusal exposed prompt or sent it: requests=%d diagnostics=%q", sent, diag.String())
	}
}

func TestAssistantAskStreamsFollowUpToNamedResponsibility(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(i int, _ wire.Request) string {
		return answer([]string{"original", "followed up"}[i], "")
	})
	gateway.setenv(t)
	assistantOK(t, "create", "build reviewer")
	id := field(t, assistantOK(t, "assign", "build reviewer", "triage issues"), "responsibility=")
	_, triggerDiag, code := assistantRun(t, "trigger", id)
	if code != 0 {
		t.Fatalf("trigger: %d %q", code, triggerDiag)
	}
	var out, diag strings.Builder
	if code := assistantCommand([]string{"ask", "build reviewer", "What changed?"}, &out, &diag); code != 0 || out.String() != "followed up" {
		t.Fatalf("ask: %d %q %q", code, out.String(), diag.String())
	}
	wantParts(t, diag.String(), "ask=", "conversation="+field(t, triggerDiag, "conversation="), "responsibility="+id, "outcome=completed")
	if reqs := gateway.requests(); len(reqs) != 2 || !strings.Contains(lastText(reqs[1]), "What changed?") {
		t.Fatalf("ask requests = %d", len(reqs))
	}
}
