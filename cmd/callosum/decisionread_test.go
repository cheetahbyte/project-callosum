package main

import (
	"bytes"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestReadDecisionPrintsVersionedJSONOffline(t *testing.T) {
	dir, home := workspace(t)
	g := newScripted(t, func(int, wire.Request) string {
		return answer("Finding: Clean\nEvidence: Checks passed\nRecommendation: No action\nAlternative: Rerun", "")
	})
	g.setenv(t)
	assistantOK(t, "create", "ada")
	r := field(t, assistantOK(t, "assign", "ada", "Investigate a change"), "responsibility=")
	var answerOut, triggerDiag bytes.Buffer
	if code := run([]string{"assistant", "trigger", "--trigger-id", "decision-fixture", "--timeout", "30s", r}, &answerOut, &triggerDiag); code != 0 {
		t.Fatalf("trigger fixture: %d %q", code, &triggerDiag)
	}
	runID, conv := field(t, triggerDiag.String(), "run="), field(t, triggerDiag.String(), "conversation=")
	env := []string{"CALLOSUM_HOME=" + home}
	out, diag, code := runChild(t, dir, env, "read", "decision", runID)
	want := `{"version":1,"run_id":"` + runID + `","conversation_id":"` + conv + `","available":true,"finding":"Clean","evidence":"Checks passed","recommendation":"No action","alternative":"Rerun"}` + "\n"
	if code != 0 || diag != "" || out != want {
		t.Fatalf("read decision: status %d stdout %q stderr %q; want %q", code, out, diag, want)
	}
	out, diag, code = runChild(t, dir, env, "read", "decision", "unknown")
	want = `{"version":1,"run_id":"unknown","conversation_id":"","available":false,"finding":"","evidence":"","recommendation":"","alternative":""}` + "\n"
	if code != 0 || diag != "" || out != want {
		t.Fatalf("unknown decision: status %d stdout %q stderr %q; want %q", code, out, diag, want)
	}
	if out, _, code = runChild(t, dir, env, "read", "decision"); code != 2 || out != "" {
		t.Fatalf("missing ID: status %d stdout %q; want usage error", code, out)
	}
	if n := len(g.requests()); n != 1 {
		t.Fatalf("model requests = %d, want only the fixture request", n)
	}
}
