package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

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
	var out, diag bytes.Buffer
	code = assistantFollowUpCommand([]string{"--request-id", "operator-1", id, "What changed?"}, &out, &diag)
	if code != 0 || out.String() != "followed up" {
		t.Fatalf("follow-up: %d %q %q", code, out.String(), diag.String())
	}
	wantParts(t, diag.String(), "conversation="+conv, "responsibility="+id, "outcome=completed")
	if reqs := gateway.requests(); len(reqs) != 2 || !strings.Contains(lastText(reqs[1]), "What changed?") {
		t.Fatalf("follow-up requests = %d", len(reqs))
	}
}
