package runtime_test

import (
	"io/fs"
	"os"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// A saved tool run needs no command: the runtime admits it, dispatches the
// tool in the workspace it was given and records the work.
func TestRunRecordsToolWorkInTheGivenWorkspace(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("w1", "write", `{"path":"note","content":"hello\n"}`))
		}
		return answer("done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "write a note", Model: gateway.model(), Access: inference.AccessWrite}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "done" {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if got, readErr := fs.ReadFile(os.DirFS(workspace), "note"); readErr != nil || string(got) != "hello\n" {
		t.Fatalf("note = %q, %v", got, readErr)
	}
	accepted := seen.accepted(t)
	if accepted.RunID != res.RunID {
		t.Errorf("accepted run %s, result run %s", accepted.RunID, res.RunID)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Outcome != "completed" || rec.Grant.Mode != "allow_write" || rec.Grant.Granter != "tester" || rec.Workspace != workspace {
		t.Errorf("record: outcome %q grant %+v workspace %q", rec.Outcome, rec.Grant, rec.Workspace)
	}
	changes, err := rt.Changes(t.Context(), "note")
	if err != nil || len(changes) != 1 || changes[0].RunID != res.RunID || !changes[0].Created {
		t.Errorf("changes = %+v, %v", changes, err)
	}
	turns, err := rt.Turns(t.Context(), accepted.ConversationID)
	if err != nil || len(turns) != 1 || turns[0].Prompt != "write a note" || turns[0].Answer != "done" {
		t.Errorf("turns = %+v, %v", turns, err)
	}
}

// A request that names no access gets no tools and reads nothing from the
// workspace.
func TestRunWithoutAccessOffersNoTools(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("hi") })
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "hello", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if reqs := gateway.requests(); len(reqs) != 1 || len(reqs[0].Tools) != 0 {
		t.Errorf("requests = %d, tools offered = %v", len(reqs), reqs)
	}
	if got := seen.of(runtime.EventGuidance); len(got) != 0 {
		t.Errorf("guidance events = %d, want none: no tools means nothing is read", len(got))
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil || rec.Grant.Mode != "none" {
		t.Errorf("grant mode %q, %v", rec.Grant.Mode, err)
	}
}
