package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// read prints one JSON object per view in a process without Soma settings,
// and reports failures on stderr with nothing on stdout.
func TestReadPrintsJSONViews(t *testing.T) {
	dir, home := workspace(t)
	env := []string{"CALLOSUM_HOME=" + home}
	if out, diag, code := runChild(t, dir, env, "read", "conversations"); code != 0 || out != `{"version":1,"conversations":[]}`+"\n" || diag != "" {
		t.Fatalf("empty: status %d stdout %q stderr %q", code, out, diag)
	}
	if out, diag, code := runChild(t, dir, env, "read", "threads"); code != 0 || out != `{"version":1,"threads":[]}`+"\n" || diag != "" {
		t.Fatalf("empty threads: status %d stdout %q stderr %q", code, out, diag)
	}
	if out, diag, code := runChild(t, dir, env, "read", "timeline"); code != 0 || out != `{"version":1,"runs":[],"truncated":false}`+"\n" || diag != "" {
		t.Fatalf("empty timeline: status %d stdout %q stderr %q", code, out, diag)
	}
	prompt := "first line\nuser: second line"
	p := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("", callBlock("w", "write", `{"path":"a b.txt","content":"x"}`))
		}
		return answer("ok\nassistant [failed]: still ok", usagePresent)
	})
	p.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "5s", prompt}, &out, &diag); code != 0 {
		t.Fatalf("status %d stderr %q", code, diag.String())
	}
	conv, runID := field(t, diag.String(), "conversation="), field(t, diag.String(), "run=")

	// The views as a client decodes them, with only the fields checked here.
	type view struct {
		Version       int
		Conversations []struct{ ID string }
		Threads       []struct{ ID, Title, State string }
		Turns         []struct{ Prompt, Answer string }
		Run           *struct {
			Outcome     string
			Tools       bool
			LegacyGrant *json.RawMessage `json:"legacy_grant"`
			Changes     []struct{ Path string }
		}
		Changes []struct {
			RunID string `json:"run_id"`
		}
		Runs []struct {
			RunID          string `json:"run_id"`
			ConversationID string `json:"conversation_id"`
			Status         string
			Changes        int
			Paths          []string
		}
	}
	read := func(args ...string) view {
		t.Helper()
		out, diag, code := runChild(t, dir, env, append([]string{"read"}, args...)...)
		var v view
		if code != 0 || diag != "" || strings.Count(out, "\n") != 1 || json.Unmarshal([]byte(out), &v) != nil || v.Version != 1 {
			t.Fatalf("read %v: status %d stdout %q stderr %q", args, code, out, diag)
		}
		return v
	}
	if list := read("conversations").Conversations; len(list) != 1 || list[0].ID != conv {
		t.Errorf("list = %+v", list)
	}
	if threads := read("threads").Threads; len(threads) != 1 || threads[0].ID != conv || threads[0].Title != "first line" || threads[0].State != "completed" {
		t.Errorf("threads = %+v", threads)
	}
	turns := read("conversation", conv).Turns
	if len(turns) != 1 || turns[0].Prompt != prompt || turns[0].Answer != "ok\nassistant [failed]: still ok" {
		t.Errorf("turns = %+v", turns)
	}
	if r := read("run", runID).Run; r == nil || r.Outcome != "completed" || !r.Tools || r.LegacyGrant != nil || len(r.Changes) != 1 || r.Changes[0].Path != "a b.txt" {
		t.Errorf("run = %+v", r)
	}
	if changes := read("changes", "a b.txt").Changes; len(changes) != 1 || changes[0].RunID != runID {
		t.Errorf("changes = %+v", changes)
	}

	if runs := read("timeline").Runs; len(runs) != 1 || runs[0].RunID != runID || runs[0].ConversationID != conv || runs[0].Status != "completed" ||
		runs[0].Changes != 1 || len(runs[0].Paths) != 1 || runs[0].Paths[0] != "a b.txt" {
		t.Errorf("timeline = %+v", runs)
	}

	if out, diag, code := runChild(t, dir, env, "read", "run", "0123456789abcdef"); code != 1 || out != "" || !strings.Contains(diag, "no run with that ID") {
		t.Errorf("unknown run: status %d stdout %q stderr %q", code, out, diag)
	}
	for _, args := range [][]string{{"read"}, {"read", "runs"}, {"read", "run"}, {"read", "conversations", "x"}, {"read", "timeline", "x"}, {"read", "threads", "x"}, {"--model", "m", "read", "conversations"}, {"--retain-context", "read", "conversations"}} {
		if out, _, code := runChild(t, dir, env, args...); code != 2 || out != "" {
			t.Errorf("%v: status %d stdout %q, want usage error", args, code, out)
		}
	}
}

// read assistants and read assistant NAME print the saved assistants as
// JSON without Soma settings, and refuse an unknown name or wrong
// arguments with nothing on stdout.
func TestReadPrintsAssistantViews(t *testing.T) {
	dir, home := workspace(t)
	env := []string{"CALLOSUM_HOME=" + home}
	if out, diag, code := runChild(t, dir, env, "read", "assistants"); code != 0 || out != `{"version":1,"assistants":[]}`+"\n" || diag != "" {
		t.Fatalf("empty: status %d stdout %q stderr %q", code, out, diag)
	}
	for _, args := range [][]string{
		{"assistant", "create", "tester"},
		{"assistant", "assign", "tester", "run the checks"},
		{"assistant", "remember", "tester", "likes short reports"},
	} {
		if _, diag, code := runChild(t, dir, env, args...); code != 0 {
			t.Fatalf("%v: status %d stderr %q", args, code, diag)
		}
	}
	type item struct{ ID, Name string }
	var list struct {
		Version    int
		Assistants []item
	}
	out, _, code := runChild(t, dir, env, "read", "assistants")
	if err := json.Unmarshal([]byte(out), &list); code != 0 || err != nil || list.Version != 1 || len(list.Assistants) != 1 || list.Assistants[0].Name != "tester" {
		t.Fatalf("list: status %d stdout %q: %v", code, out, err)
	}
	var detail struct {
		Version          int
		Assistant        item
		Memory           struct{ Text, Path, Problem string }
		Responsibilities []struct {
			ID, Workspace, Objective string
			Ended                    *string
			Work                     []struct{ Outcome string }
		}
	}
	out, diag, code := runChild(t, dir, env, "read", "assistant", "tester")
	if err := json.Unmarshal([]byte(out), &detail); code != 0 || err != nil || diag != "" {
		t.Fatalf("detail: status %d stdout %q stderr %q: %v", code, out, diag, err)
	}
	if detail.Assistant.ID != list.Assistants[0].ID || detail.Memory.Text != "likes short reports\n" || detail.Memory.Path == "" || detail.Memory.Problem != "" ||
		len(detail.Responsibilities) != 1 || detail.Responsibilities[0].Objective != "run the checks" || detail.Responsibilities[0].Ended != nil || len(detail.Responsibilities[0].Work) != 0 {
		t.Errorf("detail = %+v", detail)
	}
	if out, diag, code := runChild(t, dir, env, "read", "assistant", "nobody"); code != 1 || out != "" || diag == "" {
		t.Errorf("unknown assistant: status %d stdout %q stderr %q", code, out, diag)
	}
	for _, args := range [][]string{{"read", "assistant"}, {"read", "assistants", "x"}} {
		if out, _, code := runChild(t, dir, env, args...); code != 2 || out != "" {
			t.Errorf("%v: status %d stdout %q, want usage error", args, code, out)
		}
	}
}

func TestReadProjectsListsProjectsFromAnyDirectory(t *testing.T) {
	dir, home := workspace(t)
	env := []string{"CALLOSUM_HOME=" + home}
	if _, diag, code := runChild(t, dir, env, "project", "create", "crumble"); code != 0 {
		t.Fatalf("create: status %d stderr %q", code, diag)
	}
	out, diag, code := runChild(t, t.TempDir(), env, "read", "projects")
	var view runtime.ProjectsView
	if err := json.Unmarshal([]byte(out), &view); code != 0 || err != nil || view.Version != runtime.ReadVersion || len(view.Projects) != 1 || view.Projects[0].Name != "crumble" {
		t.Fatalf("read projects: status %d stdout %q stderr %q: %v", code, out, diag, err)
	}
}

func TestReadWorkViewsOffline(t *testing.T) {
	dir, _ := workspace(t)
	fixtureRepo(t, dir)
	for _, args := range [][]string{{"today"}, {"feedback"}, {"feedback", dir}, {"workspace-cleanup"}} {
		var out, diag bytes.Buffer
		code := run(append([]string{"read"}, args...), &out, &diag)
		var view struct{ Version int }
		if code != 0 || diag.Len() != 0 || json.Unmarshal(out.Bytes(), &view) != nil || view.Version != runtime.ReadVersion {
			t.Errorf("read %v: status %d stdout %q stderr %.100q", args, code, &out, &diag)
		}
	}
}

func TestFeedbackAndTodayPointToSameSavedRun(t *testing.T) {
	dir, home := workspace(t)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls("", callBlock("feedback", "report_feedback", `{"problem":"Missing staging environment"}`))
		}
		return answer("private-answer", "")
	})
	gateway.setenv(t)
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"--timeout", "10s", "Run the integration tests"}, &out, &diag); code != 0 {
		t.Fatalf("start: status %d stderr %s", code, &diag)
	}
	conv, runID := field(t, diag.String(), "conversation="), field(t, diag.String(), "run=")
	for _, name := range []string{"today", "feedback"} {
		data, stderr, status := runChild(t, dir, []string{"CALLOSUM_HOME=" + home}, "read", name)
		if status != 0 || stderr != "" || !json.Valid([]byte(data)) || !strings.Contains(data, conv) || !strings.Contains(data, runID) {
			t.Fatalf("read %s: status %d stdout %s stderr %s", name, status, data, stderr)
		}
		if strings.Contains(data, "private-answer") || strings.Contains(data, "Missing staging environment") != (name == "feedback") {
			t.Fatalf("unexpected contents in %s: %s", name, data)
		}
	}
}
