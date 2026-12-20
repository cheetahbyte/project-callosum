package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// TestEphemeralAgentRunReadsTheWorkspace: a flagless ephemeral prompt reads
// a workspace file; its contents reach the model but not the diagnostics.
func TestEphemeralAgentRunReadsTheWorkspace(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "note.txt", "marker-734")
	p := newScripted(t, func(n int, req wire.Request) string {
		wantTools(t, req, agentTools...)
		if n == 0 {
			return calls("", callBlock("lookup", "read", `{"path":"note.txt"}`))
		}
		last := lastMessage(req)
		if last.Role != "tool" || last.CallID != "lookup" || len(last.Blocks) == 0 || !strings.Contains(last.Blocks[0].Text, "marker-734") {
			t.Errorf("expected file contents paired with lookup, got %+v", last)
		}
		return answer("found", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	status := run([]string{"--ephemeral", "--timeout", "5s", "inspect file"}, &out, &diag)
	if strings.Contains(diag.String(), "marker-734") {
		t.Error("file contents leaked into diagnostics")
	}
	if status != 0 || len(p.requests()) != 2 || out.String() != "found" || !strings.Contains(diag.String(), "tool=read") {
		t.Fatalf("status=%d requests=%d stdout=%q stderr=%q", status, len(p.requests()), out.String(), diag.String())
	}
}
