package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// agentWork is a gateway that has the run write a note and run a harmless
// shell command in its workspace, then answers "done".
func agentWork(t *testing.T) *scripted {
	t.Helper()
	return newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(
				callBlock("w1", "write", `{"path":"note","content":"hello\n"}`),
				callBlock("s1", "shell", `{"command":"printf x > marker.txt"}`))
		}
		return answer("done")
	})
}

// wantAgentEffects checks that the note and the shell's marker exist in
// workspace.
func wantAgentEffects(t *testing.T, workspace string) {
	t.Helper()
	dir := os.DirFS(workspace)
	if got, err := fs.ReadFile(dir, "note"); err != nil || string(got) != "hello\n" {
		t.Errorf("note = %q, %v", got, err)
	}
	if got, err := fs.ReadFile(dir, "marker.txt"); err != nil || string(got) != "x" {
		t.Errorf("marker.txt = %q, %v", got, err)
	}
}

// A saved run needs no option to be an agent: it is offered every
// workspace tool and delegation, its write and shell command take effect in
// the given workspace, and its work is recorded without a grant.
func TestDurableRunIsAnAgentWithEveryTool(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	gateway := agentWork(t)
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "write a note", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "done" {
		t.Fatalf("run: %+v, %v", res, err)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	for i, r := range reqs {
		if names := toolNames(r); !slices.Equal(names, rootTools) {
			t.Errorf("request %d offered %v, want %v", i+1, names, rootTools)
		}
	}
	wantAgentEffects(t, workspace)
	if got := seen.of(runtime.EventGuidance); len(got) != 1 || got[0].Guidance.Loaded || got[0].Guidance.Skipped == "" {
		t.Errorf("guidance events = %+v, want one skipped", got)
	}
	accepted := seen.accepted(t)
	if accepted.RunID != res.RunID {
		t.Errorf("accepted run %s, result run %s", accepted.RunID, res.RunID)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Outcome != "completed" || !rec.Tools || rec.LegacyGrant != nil || rec.Workspace != workspace {
		t.Errorf("record: outcome %q tools %v legacy grant %+v workspace %q", rec.Outcome, rec.Tools, rec.LegacyGrant, rec.Workspace)
	}
	if ops := operations(rec); !slices.Equal(ops, []string{"write:allowed:ok:confirmed", "shell:allowed:ok:untracked"}) {
		t.Errorf("operations = %v", ops)
	}
	for _, e := range rec.Entries {
		if op := e.Operation; op != nil && op.LegacyGrantID != "" {
			t.Errorf("operation %s names legacy grant %q", op.ID, op.LegacyGrantID)
		}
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

// An ephemeral run is an agent too: it is offered the workspace tools (no
// delegation, which needs saved history) and its effects persist, while
// nothing is saved.
func TestEphemeralRunIsAnAgentWithEveryTool(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(t.TempDir(), "never")
	rt := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	gateway := agentWork(t)
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "write a note", Model: gateway.model(), Ephemeral: true}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "done" {
		t.Fatalf("run: %+v, %v", res, err)
	}
	for i, r := range gateway.requests() {
		if names := toolNames(r); !slices.Equal(names, agentTools) {
			t.Errorf("request %d offered %v, want %v", i+1, names, agentTools)
		}
	}
	wantAgentEffects(t, workspace)
	var finished []string
	for _, e := range seen.of(runtime.EventProgress) {
		if tool := e.Progress.Tool; e.Progress.Kind == inference.EventTool && tool.Phase == inference.ToolFinished {
			finished = append(finished, tool.Name+":"+string(tool.Outcome)+":"+tool.ChangedPath)
		}
	}
	if !slices.Equal(finished, []string{"write:ok:note", "shell:ok:"}) {
		t.Errorf("finished tools = %v", finished)
	}
	if got := seen.of(runtime.EventAccepted); len(got) != 0 {
		t.Errorf("an ephemeral run was accepted into history: %+v", got)
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("data directory: %v, want it never created", err)
	}
}

// A file-tool path that leaves the workspace is an invalid argument: the
// call is recorded as rejected, never dispatched, and nothing is recorded
// as denied. Shell remains the way to reach outside.
func TestOutsidePathIsRejectedNotDispatched(t *testing.T) {
	var dispatched atomic.Int32
	seams := runtime.Seams{WrapCall: func(next runtime.ToolCall) runtime.ToolCall {
		return func(ctx context.Context, name string, args json.RawMessage) (string, error) {
			dispatched.Add(1)
			return next(ctx, name, args)
		}
	}}
	rt, workspace, _ := host(t, seams)
	escape := filepath.Join(filepath.Dir(workspace), "escape-"+filepath.Base(workspace))
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(
				callBlock("w1", "write", `{"path":"../`+filepath.Base(escape)+`","content":"x"}`),
				callBlock("r1", "read", `{"path":"/etc/hosts"}`))
		}
		return answer("done")
	})
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "escape", Model: gateway.model()}, nil)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if n := dispatched.Load(); n != 0 {
		t.Errorf("%d calls dispatched, want none", n)
	}
	if _, statErr := os.Lstat(escape); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("outside file: %v, want it never created", statErr)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if text := lastText(reqs[1]); !strings.Contains(text, "rejected") || strings.Contains(text, "denied") {
		t.Errorf("tool result %q, want a rejection", text)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if ops := operations(rec); !slices.Equal(ops, []string{"write:rejected:rejected:none", "read:rejected:rejected:none"}) {
		t.Errorf("operations = %v", ops)
	}
}
