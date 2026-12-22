//go:build darwin || linux

package runtime_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// operations returns the operation previews of tool seen so far.
func (e *events) operations(tool string) []inference.OperationActivity {
	var out []inference.OperationActivity
	for _, ev := range e.of(runtime.EventProgress) {
		if a := ev.Progress.Activity; a != nil && a.Operation != nil && a.Operation.Name == tool {
			out = append(out, *a.Operation)
		}
	}
	return out
}

func (e *events) awaitOperation(t *testing.T, tool string, ok func(inference.OperationActivity) bool) inference.OperationActivity {
	t.Helper()
	for until := time.Now().Add(15 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
		for _, op := range e.operations(tool) {
			if ok(op) {
				return op
			}
		}
	}
	t.Fatalf("no such %s preview in %+v", tool, e.operations(tool))
	return inference.OperationActivity{}
}

const activityUsage = `,"usage":{"input":12,"output":3,"cacheRead":4,"cacheWrite":1}}`

// blockedCommand prints a line and a secret, then waits for the file "go".
const blockedCommand = `echo building; echo API_TOKEN=sentinel-output >&2; while [ ! -e go ]; do sleep 0.02; done; echo built`

func blockedRun(t *testing.T) *scripted {
	t.Helper()
	return newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			call := callBlock("c1", "shell", `{"command":"PASSWORD=sentinel-command; `+blockedCommand+`"}`)
			return strings.TrimSuffix(calls(call), "}") + activityUsage
		}
		return answer("Done.")
	})
}

func TestActivityShowsACommandAndItsOutputBeforeItExits(t *testing.T) {
	for _, ephemeral := range []bool{false, true} {
		t.Run(map[bool]string{false: "saved", true: "ephemeral"}[ephemeral], func(t *testing.T) {
			p := blockedRun(t)
			rt, workspace, dataDir := host(t, runtime.Seams{})
			model := p.model()
			model.Activity = true
			var seen events
			done := make(chan inference.Result, 1)
			go func() {
				res, err := rt.Run(deadline(t), runtime.Request{Prompt: "build", Model: model, Ephemeral: ephemeral}, seen.observe)
				if err != nil {
					t.Error(err)
				}
				done <- res
			}()
			live := seen.awaitOperation(t, "shell", func(op inference.OperationActivity) bool {
				return strings.Contains(op.Stdout, "building") && op.Stderr != ""
			})
			if live.Phase != inference.ToolRunning || !strings.Contains(live.Command, "echo building") {
				t.Errorf("live preview %+v", live)
			}
			if err := os.WriteFile(filepath.Join(workspace, "go"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if res := <-done; res.Outcome != inference.OutcomeCompleted {
				t.Fatalf("result %+v", res)
			}
			last := seen.operations("shell")
			if end := last[len(last)-1]; end.Phase != inference.ToolFinished || end.Stdout != "building\nbuilt\n" || end.ExitCode == nil || *end.ExitCode != 0 {
				t.Errorf("final preview %+v", end)
			}
			for _, op := range last {
				if s := op.Command + op.Stdout + op.Stderr; strings.Contains(s, "sentinel") {
					t.Errorf("secret in preview %q", s)
				}
			}
			var usage *inference.Activity
			for _, ev := range seen.of(runtime.EventProgress) {
				if a := ev.Progress.Activity; a != nil && a.Operation == nil && a.Usage != nil {
					usage = a
					break
				}
			}
			if usage == nil || usage.Requests != 1 || *usage.Usage != (inference.Usage{Input: 12, Output: 3, CacheRead: 4, CacheWrite: 1}) {
				t.Errorf("usage after the first reply: %+v", usage)
			}
			wantAbsentFromFiles(t, dataDir, "echo building", "built", "sentinel")
		})
	}
}

func wantAbsentFromFiles(t *testing.T, dir string, texts ...string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == dir {
			return fs.SkipAll // an ephemeral run leaves no directory
		}
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path) //nolint:gosec // A file of this test's data directory.
		if err != nil {
			return err
		}
		for _, text := range texts {
			if bytes.Contains(data, []byte(text)) {
				t.Errorf("%s holds %q", path, text)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestActivityIsNotSentWithoutOptingIn(t *testing.T) {
	p := blockedRun(t)
	rt, workspace, _ := host(t, runtime.Seams{})
	if err := os.WriteFile(filepath.Join(workspace, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var seen events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "build", Model: p.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	for _, ev := range seen.of(runtime.EventProgress) {
		if ev.Progress.Activity != nil {
			t.Errorf("unrequested preview %+v", ev.Progress.Activity)
		}
	}
}

func TestActivityOfFileToolsNamesTheirPath(t *testing.T) {
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("c1", "write", `{"path":"a.txt","content":"sentinel-content"}`), callBlock("c2", "list", `{"path":"."}`))
		}
		return answer("Done.")
	})
	rt, _, _ := host(t, runtime.Seams{})
	model := p.model()
	model.Activity = true
	var seen events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "write", Model: model}, seen.observe); err != nil {
		t.Fatal(err)
	}
	for tool, path := range map[string]string{"write": "a.txt", "list": "."} {
		ops := seen.operations(tool)
		if len(ops) != 2 || ops[0].Phase != inference.ToolStarted || ops[1].Phase != inference.ToolFinished || ops[0].Path != path || ops[1].Path != path {
			t.Errorf("%s previews %+v", tool, ops)
		}
		for _, op := range ops {
			if op.Command != "" || op.Stdout != "" {
				t.Errorf("%s preview carries more than its path: %+v", tool, op)
			}
		}
	}
}

func TestActivityOutputPressureDoesNotDelayCancellation(t *testing.T) {
	p := newScripted(t, func(int, wire.Request) string {
		return calls(callBlock("c1", "shell", `{"command":"yes noisy-line","timeout_seconds":600}`))
	})
	rt, _, _ := host(t, runtime.Seams{})
	model := p.model()
	model.Activity = true
	ctx, cancel := context.WithCancel(deadline(t))
	var seen events
	done := make(chan inference.Result, 1)
	go func() {
		res, _ := rt.Run(ctx, runtime.Request{Prompt: "flood", Model: model}, seen.observe)
		done <- res
	}()
	seen.awaitOperation(t, "shell", func(op inference.OperationActivity) bool { return op.PreviewTruncated && op.Stdout != "" })
	cancel()
	select {
	case res := <-done:
		if res.Outcome != inference.OutcomeCancelled {
			t.Errorf("outcome %s", res.Outcome)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not stop under output pressure")
	}
	ops := seen.operations("shell")
	if end := ops[len(ops)-1]; end.Phase != inference.ToolFinished || end.Outcome != inference.ToolCancelled {
		t.Errorf("last preview %+v", end.ToolInfo)
	}
	for _, op := range ops {
		if len(op.Stdout) > 8<<10 {
			t.Errorf("preview of %d bytes", len(op.Stdout))
		}
	}
}

// A chat's separate session belongs to another run: the client can tell its
// previews from those of the chat.
func TestActivityOfAChatSessionNamesItsOwnRun(t *testing.T) {
	p := newScripted(t, func(n int, req wire.Request) string {
		switch {
		case n == 0:
			return calls(callBlock("c1", "start_session", `{"instructions":"activity-task"}`))
		case strings.Contains(lastText(req), "activity-task") && !strings.Contains(lastText(req), "activity-chat"):
			return calls(callBlock("w1", "shell", `{"command":"echo from-session"}`))
		}
		return answer("Done.")
	})
	rt, _, _ := host(t, runtime.Seams{})
	ctx := deadline(t)
	project, assistant := createProject(t, rt), createAssistant(t, rt, "ada")
	addAgent(t, rt, project.ID, assistant.ID)
	model := p.model()
	model.Activity = true
	var seen events
	if _, _, err := rt.ProjectAgentChat(ctx, project.ID, assistant.ID, "activity-chat", runtime.AgentRunOptions{ID: "one", Model: model, Observe: seen.observe}); err != nil {
		t.Fatal(err)
	}
	started := seen.of(runtime.EventProjectSessionStarted)
	if len(started) != 1 {
		t.Fatalf("%d sessions started", len(started))
	}
	found := false
	for _, ev := range seen.of(runtime.EventProgress) {
		if a := ev.Progress.Activity; a != nil && a.Operation != nil && a.Operation.Name == "shell" {
			found = true
			if ev.RunID != started[0].Accepted.RunID {
				t.Errorf("session preview attributed to run %s, want %s", ev.RunID, started[0].Accepted.RunID)
			}
		}
	}
	if !found {
		t.Error("no preview of the session's command")
	}
}
