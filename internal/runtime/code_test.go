package runtime_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// codeArgs is the arguments object of a code call with script.
func codeArgs(t *testing.T, script string) string {
	t.Helper()
	args, err := json.Marshal(map[string]string{"script": script})
	if err != nil {
		t.Fatal(err)
	}
	return string(args)
}

// write creates a file of the workspace.
func write(t *testing.T, workspace, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(workspace, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// nested returns the operations of rec as "tool:decision:outcome", each
// marked with "<" when it ran under the code operation parent.
func nested(rec runtime.RunRecord, parent string) []string {
	var out []string
	for _, e := range rec.Entries {
		if op := e.Operation; op != nil {
			line := op.Tool + ":" + op.Decision + ":" + op.Outcome
			if op.Parent == parent && parent != "" {
				line = "<" + line
			}
			out = append(out, line)
		}
	}
	return out
}

// An ordinary saved coding turn uses Code Mode with no option: the model
// is sent only what the script prints, each call the script makes is
// recorded under the code operation, and a later turn is sent the script
// result and nothing nested.
func TestOrdinaryTurnRunsACodeScriptAndRecordsEachNestedCall(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	write(t, workspace, "a.txt", "keep one\nSECRET-LINE\n")
	write(t, workspace, "b.txt", "SECRET-LINE\nkeep two\n")
	script := `
kept = []
for p in ["a.txt", "b.txt", "../outside.txt"]:
    r = tools.read(p)
    if "error" in r:
        print(p, "failed")
        continue
    kept += [l for l in r["content"].splitlines() if l.startswith("keep")]
tools.write({"path":"kept.txt", "content":str(kept)})
print(kept)
`
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("c1", "code", codeArgs(t, script)))
		}
		return answer("done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "filter", Model: gateway.model(), Retain: true}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.ToolCalls != 1 || res.NestedCalls != 4 {
		t.Fatalf("run: %+v, %v", res, err)
	}
	const want = "../outside.txt failed\n[\"keep one\", \"keep two\"]\n"
	if got := lastText(gateway.requests()[1]); got != want {
		t.Fatalf("the model was sent %q", got)
	}
	// Progress names the code operation on every nested call.
	var parent string
	var progress []string
	for _, e := range seen.of(runtime.EventProgress) {
		tool := e.Progress.Tool
		if e.Progress.Kind != inference.EventTool || tool.Phase != inference.ToolFinished {
			continue
		}
		if tool.Name == "code" {
			parent = tool.OperationID
		}
		progress = append(progress, tool.Name+":"+string(tool.Outcome)+":"+tool.ParentID)
	}
	if parent == "" || !slices.Equal(progress, []string{"read:ok:" + parent, "read:ok:" + parent, "read:rejected:" + parent, "write:ok:" + parent, "code:ok:"}) {
		t.Fatalf("progress = %v under %q", progress, parent)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got := nested(rec, parent); !slices.Equal(got, []string{"code:allowed:ok", "<read:allowed:ok", "<read:allowed:ok", "<read:rejected:rejected", "<write:allowed:ok"}) {
		t.Fatalf("operations = %v", got)
	}
	if len(rec.Calls) != 1 || rec.Calls[0].Tool != "code" || rec.Calls[0].OperationID != parent {
		t.Fatalf("reply calls = %+v", rec.Calls)
	}

	// The next turn of the conversation resends the code call with what it
	// printed; file content the script read never enters the context.
	next, err := rt.Run(deadline(t), runtime.Request{Prompt: "and now?", Model: gateway.model(), Conversation: seen.accepted(t).ConversationID}, nil)
	if err != nil || next.Outcome != inference.OutcomeCompleted {
		t.Fatalf("next: %+v, %v", next, err)
	}
	sent, err := json.Marshal(gateway.requests()[2].Messages)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sent), "SECRET-LINE") || !strings.Contains(string(sent), "keep two") {
		t.Fatalf("the next turn sent %s", sent)
	}
}

// A script that would need gigabytes ends at its memory limit: the model is
// told why, the turn goes on, and the code call settles in the history.
func TestMemoryHeavyScriptEndsWithoutEndingTheTurn(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("c1", "code", codeArgs(t, "x = [0] * 1024\nwhile True:\n    x = x + x")))
		}
		return answer("recovered")
	})
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "go", Model: gateway.model()}, nil)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "recovered" {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if got := lastText(gateway.requests()[1]); !strings.Contains(got, "more memory than allowed") {
		t.Fatalf("the model was sent %q", got)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got := operations(rec); !slices.Equal(got, []string{"code:allowed:error:none"}) {
		t.Fatalf("operations = %v", got)
	}
}

// Cancelling a turn while a script computes stops the script and the turn;
// the code call is recorded as cancelled.
func TestCancellingATurnStopsItsComputingScript(t *testing.T) {
	var cancel func()
	seams := runtime.Seams{WrapCall: func(call runtime.ToolCall) runtime.ToolCall {
		return func(ctx context.Context, name string, args json.RawMessage) (string, error) {
			res, err := call(ctx, name, args)
			cancel() // the script goes on computing after this call returns
			return res, err
		}
	}}
	rt, workspace, _ := host(t, seams)
	write(t, workspace, "a.txt", "x\n")
	gateway := newScripted(t, func(int, wire.Request) string {
		return calls(callBlock("c1", "code", codeArgs(t, "tools.read(\"a.txt\")\nwhile True:\n    pass")))
	})
	ctx, stop := context.WithCancel(deadline(t))
	cancel = stop
	res, err := rt.Run(ctx, runtime.Request{Prompt: "go", Model: gateway.model()}, nil)
	if err != nil || res.Outcome != inference.OutcomeCancelled || res.NestedCalls != 1 {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Fatalf("requests after cancellation = %d", n)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if got := operations(rec); !slices.Equal(got, []string{"code:allowed:cancelled:unknown", "read:allowed:ok:none"}) {
		t.Fatalf("operations = %v", got)
	}
}
