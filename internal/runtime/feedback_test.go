package runtime_test

import (
	"context"
	"database/sql"
	"encoding/json"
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

func reportFeedback(id, args string) string { return callBlock(id, "report_feedback", args) }

func feedbackEntries(t *testing.T, dataDir, workspace string) []runtime.FeedbackItem {
	t.Helper()
	view, err := runtime.New(runtime.Options{DataDir: dataDir}).ReadFeedback(t.Context(), workspace)
	if err != nil || view.Version != runtime.ReadVersion {
		t.Fatalf("read feedback: %+v, %v", view, err)
	}
	return view.Entries
}

func feedbackDB(t *testing.T, dataDir string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dataDir, "history.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestFeedbackSurvivesReloadAndOpensItsSession(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(reportFeedback("f1", `{"problem":"go test times out"}`))
		}
		return answer("done")
	})
	before := time.Now()
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "test it", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 || lastText(reqs[1]) != "recorded" {
		t.Fatalf("%d requests, tool result %q; want 2 and recorded", len(reqs), lastText(reqs[len(reqs)-1]))
	}

	accepted := seen.accepted(t)
	entries := feedbackEntries(t, dataDir, "")
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want one", entries)
	}
	got := entries[0]
	if got.ID == "" || got.RecordedAt.Before(before) || got.RecordedAt.After(time.Now()) {
		t.Errorf("identity or time not filled in: %+v", got)
	}
	got.ID, got.RecordedAt = "", time.Time{}
	want := runtime.FeedbackItem{
		Kind: "agent", Problem: "go test times out", Workspace: workspace,
		ConversationID: accepted.ConversationID, RunID: accepted.RunID, SessionAvailable: true,
	}
	if got != want {
		t.Errorf("entry = %+v, want %+v", got, want)
	}

	reloaded := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	conversation, err := reloaded.ReadConversation(t.Context(), got.ConversationID)
	if err != nil || len(conversation.Turns) != 1 || conversation.Turns[0].Prompt != "test it" {
		t.Errorf("conversation = %+v, %v", conversation, err)
	}
	if run, err := reloaded.ReadRun(t.Context(), got.RunID); err != nil || run.Run.ConversationID != got.ConversationID {
		t.Errorf("run = %+v, %v", run, err)
	}
}

func TestFeedbackFiltersByWorkspaceNewestFirst(t *testing.T) {
	first, workspace, dataDir := host(t, runtime.Seams{})
	other, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second := runtime.New(runtime.Options{DataDir: dataDir, Workspace: other})
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if lastText(req) == "recorded" {
			return answer("done")
		}
		return calls(reportFeedback("f", `{"problem":"`+lastText(req)+`"}`))
	})
	for _, run := range []struct {
		rt     *runtime.Runtime
		prompt string
	}{{first, "one"}, {second, "two"}, {first, "three"}} {
		if _, err := run.rt.Run(deadline(t), runtime.Request{Prompt: run.prompt, Model: gateway.model()}, nil); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(workspace, link); err != nil {
		t.Fatal(err)
	}
	for filter, want := range map[string]string{"": "three two one", workspace: "three one", link: "three one", other: "two", filepath.Join(other, "gone"): ""} {
		var problems []string
		for _, e := range feedbackEntries(t, dataDir, filter) {
			problems = append(problems, e.Problem)
		}
		if got := strings.Join(problems, " "); got != want {
			t.Errorf("filter %q = %q, want %q", filter, got, want)
		}
	}
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	if got := feedbackEntries(t, dataDir, other); len(got) != 1 {
		t.Errorf("entries of a removed workspace = %+v, want one", got)
	}
	var input *inference.InputError
	if _, err := first.ReadFeedback(t.Context(), "relative"); !errors.As(err, &input) {
		t.Errorf("relative filter: %v, want an input error", err)
	}
}

func TestDelegatedWorkerFeedbackNamesItsTree(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, "WORKER-BRIEF"):
			if delegReplies(req) == 0 {
				return calls(reportFeedback("f1", `{"problem":"user cannot sign in","kind":"user","workaround":"used a token","suggestion":"explain the error"}`))
			}
			return answer("worker done")
		case delegReplies(req) == 0:
			return calls(delegBlock("d1", map[string]any{"brief": "WORKER-BRIEF"}))
		}
		return answer("root done")
	})
	var seen events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: gateway.model()}, seen.observe); err != nil {
		t.Fatal(err)
	}
	root, worker := seen.accepted(t), delegOnly(t, &seen, runtime.EventChildAccepted).RunID
	entries := feedbackEntries(t, dataDir, "")
	if len(entries) != 1 {
		t.Fatalf("entries = %+v, want one", entries)
	}
	got := entries[0]
	if got.Kind != "user" || got.Problem != "user cannot sign in" || got.Workaround != "used a token" || got.Suggestion != "explain the error" {
		t.Errorf("report = %+v", got)
	}
	if got.RunID != worker || got.RootRunID != root.RunID || got.ParentConversationID != root.ConversationID ||
		got.ConversationID != delegRecord(t, rt, worker).ConversationID {
		t.Errorf("links = %+v, want worker %s of root %+v", got, worker, root)
	}
}

func TestAssistantFeedbackNamesTheAssistant(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		last := lastText(req)
		switch {
		case last == "recorded" && strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return answer("assigned work done")
		case last == "recorded":
			return calls(startWork("work", s.crumble.ID, "Fix it"))
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return calls(reportFeedback("f2", `{"problem":"in assigned work"}`))
		case strings.HasSuffix(last, "Look into it"):
			return calls(reportFeedback("f1", `{"problem":"in main chat"}`))
		}
		return answer("ok")
	})
	if _, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Look into it", runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
		t.Fatal(err)
	}
	entries := feedbackEntries(t, s.data, "")
	if len(entries) != 2 || entries[0].Problem != "in assigned work" || entries[1].Problem != "in main chat" {
		t.Fatalf("entries = %+v", entries)
	}
	for _, e := range entries {
		if e.AssistantID != s.assistant.ID || e.Assistant != "callo" {
			t.Errorf("%s: assistant = %q %q", e.Problem, e.AssistantID, e.Assistant)
		}
	}
}

func dataFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := fs.ReadFile(root, path)
		files[path] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestEphemeralFeedbackIsNotRecorded(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	if len(feedbackEntries(t, dataDir, "")) != 0 {
		t.Fatal("a new journal is not empty")
	}
	before := dataFiles(t, dataDir)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(reportFeedback("f1", `{"problem":"private"}`))
		}
		return answer("done")
	})
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "try", Model: gateway.model(), Ephemeral: true}, nil)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if got := lastText(gateway.requests()[1]); got != "not recorded: ephemeral run" {
		t.Errorf("tool result = %q", got)
	}
	after := dataFiles(t, dataDir)
	if len(after) != len(before) {
		t.Errorf("data files = %d, want %d", len(after), len(before))
	}
	for path, content := range before {
		if after[path] != content {
			t.Errorf("%s changed", filepath.Base(path))
		}
	}
}

func TestInvalidFeedbackIsRefusedAndTheRunContinues(t *testing.T) {
	oversized, err := json.Marshal(map[string]string{"problem": "p", "suggestion": strings.Repeat("x", 2001)})
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ args, want string }{
		"missing":   {`{}`, `"problem" is required`},
		"empty":     {`{"problem":""}`, `"problem" must not be empty`},
		"blank":     {`{"problem":" \n"}`, `"problem" must not be empty`},
		"oversized": {string(oversized), `"suggestion" must be at most 2000 bytes`},
		"kind":      {`{"problem":"p","kind":"other"}`, `"kind" must be one of agent, user`},
		"an ID":     {`{"problem":"p","run_id":"x"}`, "only the fields"},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _, dataDir := host(t, runtime.Seams{})
			gateway := newScripted(t, func(n int, _ wire.Request) string {
				if n == 0 {
					return calls(reportFeedback("f1", tc.args))
				}
				return answer("done")
			})
			res, err := rt.Run(deadline(t), runtime.Request{Prompt: "try", Model: gateway.model()}, nil)
			if err != nil || res.Outcome != inference.OutcomeCompleted {
				t.Fatalf("run: %+v, %v", res, err)
			}
			if m := delegToolResult(t, gateway.requests()[1], "f1"); !m.IsError || !strings.Contains(m.Text(), tc.want) {
				t.Errorf("result: error %v %q, want %q", m.IsError, m.Text(), tc.want)
			}
			if got := feedbackEntries(t, dataDir, ""); len(got) != 0 {
				t.Errorf("entries = %+v, want none", got)
			}
		})
	}
}

func TestFailedFeedbackWriteLeavesTheRunWorking(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	feedbackEntries(t, dataDir, "")
	if _, err := feedbackDB(t, dataDir).ExecContext(t.Context(), `CREATE TRIGGER broken BEFORE INSERT ON feedback BEGIN SELECT RAISE(ABORT, 'secret detail'); END`); err != nil {
		t.Fatal(err)
	}
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(reportFeedback("f1", `{"problem":"p"}`))
		}
		return answer("done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: "try", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	m := delegToolResult(t, gateway.requests()[1], "f1")
	if !m.IsError || !strings.HasPrefix(m.Text(), "not recorded: ") || strings.Contains(m.Text(), "secret detail") {
		t.Errorf("result: error %v %q", m.IsError, m.Text())
	}
	if rec := delegRecord(t, rt, seen.accepted(t).RunID); rec.Outcome != "completed" {
		t.Errorf("saved outcome = %q", rec.Outcome)
	}
	if got := feedbackEntries(t, dataDir, ""); len(got) != 0 {
		t.Errorf("entries = %+v, want none", got)
	}
}

func TestCancellationKeepsOnlyCommittedFeedback(t *testing.T) {
	for barrier, want := range map[string]int{"before-feedback-commit": 0, "after-feedback": 1} {
		t.Run(barrier, func(t *testing.T) {
			ctx, cancel := context.WithCancel(deadline(t))
			defer cancel()
			reached := false
			rt, _, dataDir := host(t, runtime.Seams{Barrier: func(name string) {
				if name == barrier {
					reached = true
					cancel()
				}
			}})
			gateway := newScripted(t, func(int, wire.Request) string {
				return calls(reportFeedback("f1", `{"problem":"p"}`))
			})
			res, err := rt.Run(ctx, runtime.Request{Prompt: "try", Model: gateway.model()}, nil)
			if err != nil || res.Outcome != inference.OutcomeCancelled || !reached {
				t.Fatalf("run: %+v, %v (barrier reached %v)", res, err, reached)
			}
			if got := feedbackEntries(t, dataDir, ""); len(got) != want {
				t.Errorf("entries = %+v, want %d", got, want)
			}
		})
	}
}

func TestFeedbackOutlivesItsSession(t *testing.T) {
	rt, _, dataDir := host(t, runtime.Seams{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(reportFeedback("f1", `{"problem":"p"}`))
		}
		return answer("done")
	})
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "try", Model: gateway.model()}, nil); err != nil {
		t.Fatal(err)
	}
	saved := feedbackEntries(t, dataDir, "")[0]
	if _, err := feedbackDB(t, dataDir).ExecContext(t.Context(), `PRAGMA foreign_keys = 0; DELETE FROM runs; DELETE FROM conversations`); err != nil {
		t.Fatal(err)
	}
	saved.SessionAvailable = false
	if got := feedbackEntries(t, dataDir, ""); len(got) != 1 || got[0] != saved {
		t.Errorf("entries = %+v, want %+v", got, saved)
	}
}
