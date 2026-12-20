package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// TestEphemeralAgentRunEditsWithRevision: an agent run reads a file and
// edits it with the revision it got; the edit persists and is reported.
func TestEphemeralAgentRunEditsWithRevision(t *testing.T) {
	t.Chdir(t.TempDir())
	writeFile(t, "color", "red")
	p := newScripted(t, func(n int, req wire.Request) string {
		wantTools(t, req, agentTools...)
		switch n {
		case 0:
			return calls("", callBlock("lookup", "read", `{"path":"color"}`))
		case 1:
			rev := revisionOf(t, lastMessage(req))
			return calls("", callBlock("replace", "edit", fmt.Sprintf(`{"path":"color","revision":%q,"old":"red","new":"blue"}`, rev)))
		}
		if last := lastMessage(req); last.CallID != "replace" || last.IsError {
			t.Errorf("edit result = %+v", last)
		}
		return answer("finished", "")
	})
	p.setenv(t)
	var out, diag bytes.Buffer
	status := run([]string{"--ephemeral", "--timeout", "5s", "change color"}, &out, &diag)
	got, err := os.ReadFile("color")
	if status != 0 || out.String() != "finished" || err != nil || string(got) != "blue" || !strings.Contains(diag.String(), `changed="color"`) {
		t.Fatalf("status=%d stdout=%q file=%q error=%v stderr=%q", status, out.String(), got, err, diag.String())
	}
}
