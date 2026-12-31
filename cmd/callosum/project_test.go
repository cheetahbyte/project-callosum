package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// projectRun runs `callosum project ARGS` in this process.
func projectRun(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, diag bytes.Buffer
	code = run(append([]string{"project"}, args...), &out, &diag)
	return out.String(), diag.String(), code
}

// projectJSON runs a project subcommand that must succeed and decodes its
// single JSON object into v.
func projectJSON(t *testing.T, v any, args ...string) {
	t.Helper()
	out, diag, code := projectRun(t, args...)
	if code != 0 {
		t.Fatalf("project %q: status %d, stdout %q, stderr %q", args, code, out, diag)
	}
	if strings.Count(out, "\n") != 1 {
		t.Fatalf("project %q: stdout %q, want one JSON line", args, out)
	}
	if err := json.Unmarshal([]byte(out), v); err != nil {
		t.Fatalf("project %q: %v in %q", args, err, out)
	}
}

func TestProjectCommandTakesOverDirectWorkAndReportsJSON(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", shortHome(t))
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	gateway.setenv(t)
	ada := field(t, assistantOK(t, "create", "ada"), "assistant=")

	var created runtime.ProjectReadView
	projectJSON(t, &created, "create", "callosum")
	if created.Version != runtime.ReadVersion || created.Project.Name != "callosum" || len(created.Workspaces) != 1 || len(created.Agents) != 0 {
		t.Fatalf("created = %+v, want one workspace and no agent", created)
	}

	// Direct work first, unchanged by the project.
	startCurrentWorkspaceHost(t)
	var out, diag bytes.Buffer
	if code := run([]string{"start the refactor"}, &out, &diag); code != 0 || out.String() != "done" {
		t.Fatalf("direct prompt: status %d, stdout %q, stderr %q", code, out.String(), diag.String())
	}
	var convs runtime.ConversationsView
	out.Reset()
	if code := run([]string{"read", "conversations"}, &out, &diag); code != 0 || json.Unmarshal(out.Bytes(), &convs) != nil || len(convs.Conversations) != 1 {
		t.Fatalf("read conversations: status %d, %q", code, out.String())
	}
	conv := convs.Conversations[0].ID

	var added runtime.ProjectReadView
	projectJSON(t, &added, "agent", "add", "ada")
	if len(added.Agents) != 1 || added.Agents[0].AssistantID != ada || added.Agents[0].State != "associated" {
		t.Fatalf("after add = %+v", added.Agents)
	}
	var taken struct {
		Version int              `json:"version"`
		Work    runtime.WorkItem `json:"work"`
	}
	projectJSON(t, &taken, "takeover", "ada", conv)
	if taken.Work.Kind != "takeover" || taken.Work.ConversationID != conv || !taken.Work.Responsible {
		t.Fatalf("takeover = %+v", taken)
	}

	var turned struct {
		Version int                  `json:"version"`
		Run     runtime.AgentRunItem `json:"run"`
	}
	projectJSON(t, &turned, "turn", "--json", "--request-id", "t1", "--timeout", "30s", "ada", conv, "finish the refactor")
	if turned.Run.Outcome != "completed" || turned.Run.ConversationID != conv || turned.Run.RequestID != runtime.AgentTurnRequestPrefix+"t1" {
		t.Fatalf("turn = %+v", turned)
	}
	var assigned struct {
		Run runtime.AgentRunItem `json:"run"`
	}
	projectJSON(t, &assigned, "assign", "--json", "--request-id", "a1", "ada", "update the changelog")
	if assigned.Run.Outcome != "completed" || assigned.Run.ConversationID == conv {
		t.Fatalf("assign = %+v, want a completed run in a new conversation", assigned)
	}

	var who runtime.AttributionView
	projectJSON(t, &who, "who", conv)
	if who.HolderID != ada || len(who.Runs) != 2 || who.Runs[0].AssistantID != "" || who.Runs[1].AssistantID != ada || who.Runs[1].RunID != turned.Run.RunID {
		t.Fatalf("who = %+v", who)
	}
	var status runtime.ProjectReadView
	projectJSON(t, &status, "status")
	if len(status.Agents) != 1 || len(status.Agents[0].Work) != 2 {
		t.Fatalf("status = %+v", status)
	}
	var list runtime.ProjectsView
	projectJSON(t, &list, "list")
	if len(list.Projects) != 1 || list.Projects[0].ID != created.Project.ID {
		t.Fatalf("list = %+v", list)
	}
	if n := len(gateway.requests()); n != 3 {
		t.Fatalf("requests = %d, want 3", n)
	}

	// Without --json an agent run streams like a prompt.
	stdout, stderr, code := projectRun(t, "turn", "ada", conv, "one more")
	if code != 0 || stdout != "done" {
		t.Fatalf("streamed turn: status %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	wantParts(t, lineFor(t, lines(stderr), "agent-run ", ""), "outcome=completed", "conversation="+conv)

	var removed runtime.ProjectReadView
	projectJSON(t, &removed, "agent", "remove", "ada")
	if removed.Agents[0].State != "removed" || len(removed.Agents[0].Work) != 2 {
		t.Fatalf("after remove = %+v", removed.Agents)
	}
	stdout, stderr, code = projectRun(t, "assign", "ada", "more")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "not an agent of this project") {
		t.Fatalf("assign after removal: status %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if n := len(gateway.requests()); n != 4 {
		t.Fatalf("requests = %d, want 4: the refused assignment sent nothing", n)
	}
}

func TestProjectCommandRejectsMisuse(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	for _, args := range [][]string{
		{}, {"create"}, {"create", " "}, {"agent", "add"}, {"agent", "grant", "ada"}, {"assign", "ada"},
		{"takeover", "ada"}, {"turn", "ada", "c"}, {"status", "a", "b"}, {"create", "--json", "x"}, {"bogus"},
		{"assign", "--revision", "main", "ada", "review"}, {"chat", "--request-id=", "ada", "review"},
		{"chat", "-json", "ada", "review"}, {"machine", "development", "local", "--clear"},
	} {
		if _, _, code := projectRun(t, args...); code != 2 {
			t.Errorf("project %q: status %d, want 2", args, code)
		}
	}
	// Outside any project the status is a refusal, not a usage error.
	if _, stderr, code := projectRun(t, "status"); code != 1 || !strings.Contains(stderr, "not attached") {
		t.Errorf("status outside a project: status %d, stderr %q", code, stderr)
	}
}

func TestProjectHelpAndPrivateParseErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"create", "--help"}, "Usage: callosum project create NAME\n"},
		{[]string{"agent", "remove", "-h"}, "Usage: callosum project agent remove ASSISTANT [PROJECT]\n"},
	} {
		out, diag, code := projectRun(t, tc.args...)
		if code != 0 || diag != "" || out != tc.want {
			t.Errorf("%v: status %d, stdout %q, stderr %q", tc.args, code, out, diag)
		}
	}
	out, diag, code := projectRun(t, "chat", "--timeout", "private-value", "ada", "private-message")
	if code != 2 || out != "" || !strings.HasPrefix(diag, "Usage:") || strings.Contains(diag, "private-") {
		t.Fatalf("parse failure: status %d, stdout %q, stderr %q", code, out, diag)
	}
}

func TestProjectChatUsesExplicitUpstreamWithoutShellDefault(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", shortHome(t))
	t.Setenv("HOME", t.TempDir())
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	gateway.setenv(t)
	t.Setenv("SOMA_UPSTREAM", "")
	assistantOK(t, "create", "ada")
	var project runtime.ProjectReadView
	projectJSON(t, &project, "create", "callosum")
	projectJSON(t, &project, "agent", "add", "ada")
	chatFixtureHost(t)
	if _, diag, code := projectRun(t, "chat", "ada", "hello"); code == 0 || !strings.Contains(diag, "SOMA_UPSTREAM") {
		t.Fatalf("missing default: status %d, stderr %q", code, diag)
	}
	putDesktopSkill(t, ".", "release", "---\nname: release\ndescription: Release\n---\nPROJECT_RELEASE_BODY\n")
	if out, diag, code := projectRun(t, "chat", "--upstream", "fixture", "--model", "fixture-model", "--skill", "release", "ada", "--", "--hello"); code != 0 || out != "done" {
		t.Fatalf("explicit target: status %d, stdout %q, stderr %q", code, out, diag)
	}
	if reqs := gateway.requests(); len(reqs) != 1 || gateway.lastUpstream() != "fixture" || reqs[0].Model != "fixture-model" || !strings.Contains(reqs[0].System, "PROJECT_RELEASE_BODY") {
		t.Fatalf("expected one request to the selected target with the project skill, got %+v", reqs)
	}
}

func TestProjectChatSessionProgress(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", shortHome(t))
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return calls("", callBlock("one", "start_session", `{"instructions":"Review the release notes"}`))
		case 1:
			return answer("Starting the review.", "")
		case 2:
			return answer("Committed abc123.", "")
		default:
			return answer("The review is done. Commit: abc123.", "")
		}
	})
	gateway.setenv(t)
	assistantOK(t, "create", "ada")
	var project runtime.ProjectReadView
	projectJSON(t, &project, "create", "callosum")
	projectJSON(t, &project, "agent", "add", "ada")
	chatFixtureHost(t)
	out, diag, code := projectRun(t, "chat", "ada", "Start the review")
	if code != 0 || out != "Starting the review." {
		t.Fatalf("status %d, chat answer %q", code, out)
	}
	var progress []string
	for line := range strings.SplitSeq(diag, "\n") {
		if strings.HasPrefix(line, "project_session") {
			progress = append(progress, line)
		}
	}
	if len(progress) != 2 || !strings.HasPrefix(progress[0], "project_session=") {
		t.Fatalf("session progress: %q", progress)
	}
	_, ids, _ := strings.Cut(progress[0], " ")
	if !strings.HasPrefix(ids, "run=") || !strings.Contains(ids, " source_run=") || progress[1] != "project_session_end=completed "+ids {
		t.Fatalf("session correlation: %q", progress)
	}
	requests := gateway.requests()
	if len(requests) != 4 {
		t.Fatalf("expected the assistant to report back automatically; got %d model requests, want 4", len(requests))
	}
	if len(requests[3].Tools) != 0 {
		t.Fatal("result delivery must not allow a new work session or workspace tools")
	}
	read := func(target any, args ...string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if run(append([]string{"read"}, args...), &stdout, &stderr) != 0 || json.Unmarshal(stdout.Bytes(), target) != nil {
			t.Fatalf("could not read %s", args[0])
		}
	}
	var chats runtime.ProjectAgentChatsView
	read(&chats, "project-agent-chats")
	if len(chats.Agents) != 1 {
		t.Fatal("expected one project chat")
	}
	var saved struct {
		Turns []struct {
			Prompt, Answer string
			Report         bool `json:"project_session_reply"`
		}
	}
	read(&saved, "conversation", chats.Agents[0].ConversationID)
	if len(saved.Turns) != 2 || !saved.Turns[1].Report || saved.Turns[1].Prompt != "" || saved.Turns[1].Answer != "The review is done. Commit: abc123." {
		t.Fatal("expected a saved assistant-only reply after the chat turn")
	}
}

func TestProjectAgentAddAndRemoveByProjectNameFromAnyDirectory(t *testing.T) {
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	ada := field(t, assistantOK(t, "create", "ada"), "assistant=")
	var created runtime.ProjectReadView
	projectJSON(t, &created, "create", "crumble")
	t.Chdir(t.TempDir()) // not a checkout of any project

	var added runtime.ProjectReadView
	projectJSON(t, &added, "agent", "--", "add", "ada", "crumble") // as the desktop app sends it
	if added.Project.ID != created.Project.ID || len(added.Agents) != 1 || added.Agents[0].AssistantID != ada || added.Agents[0].State != "associated" {
		t.Fatalf("after add = %+v", added)
	}
	var removed runtime.ProjectReadView
	projectJSON(t, &removed, "agent", "remove", "ada", "crumble")
	if len(removed.Agents) != 1 || removed.Agents[0].State != "removed" {
		t.Fatalf("after remove = %+v", removed.Agents)
	}
	if _, _, code := projectRun(t, "agent", "add", "ada", "nowhere"); code != 1 {
		t.Fatalf("unknown project: status %d, want 1", code)
	}
}

func TestProjectAssignmentAcceptsWorktreeOptions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	if _, diag, code := projectRun(t, "assign", "--worktree", "--branch", "feature", "ada", "task"); code != 1 || !strings.Contains(diag, "not attached") {
		t.Fatalf("expected the assignment to resolve the project: status=%d, %s", code, diag)
	}
}

func TestProjectAssignmentCLIIsolatesWorkAndRefusesBusySource(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	head := fixtureRepo(t, dir)
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			close(started)
			<-release
		}
		return answer("done", "")
	})
	gateway.setenv(t)
	assistantOK(t, "create", "ada")
	var p runtime.ProjectReadView
	projectJSON(t, &p, "create", "callosum")
	projectJSON(t, &p, "agent", "add", "ada")
	go func() {
		defer close(done)
		var out, diag bytes.Buffer
		if code := run([]string{"project", "assign", "ada", "hold source"}, &out, &diag); code != 0 {
			t.Errorf("hold assignment: %d %s", code, diag.String())
		}
	}()
	defer func() { close(release); <-done }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("source did not start")
	}
	if _, diag, code := projectRun(t, "assign", "ada", "busy"); code == 0 || !strings.Contains(diag, "using this directory") {
		t.Fatalf("busy assignment: %d %s", code, diag)
	}
	var work agentRunView
	projectJSON(t, &work, "assign", "--json", "--request-id", "isolated", "--name", "Second session", "--worktree", "--revision", head, "--branch", "cli-assignment", "ada", "separate task")
	if work.Run.Outcome != "completed" || len(gateway.requests()) != 2 {
		t.Fatalf("assignment = %+v, requests = %d", work, len(gateway.requests()))
	}
	projectJSON(t, &p, "status")
	if len(p.Workspaces) != 2 {
		t.Fatalf("project checkouts: %+v", p.Workspaces)
	}
}

func TestProjectMachinePreferencesSaveReadAndClear(t *testing.T) {
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	var view struct{ Role, Target string }
	projectJSON(t, &view, "machine", "testing", "paired-id/docs")
	if view.Role != "testing" || view.Target != "paired-id/docs" {
		t.Fatalf("saved preference: %+v", view)
	}
	projectJSON(t, &view, "machine", "development", "local")
	projectJSON(t, &view, "machine", "testing")
	if view.Target != "paired-id/docs" {
		t.Fatalf("reloaded preference: %+v", view)
	}
	projectJSON(t, &view, "machine", "testing", "--clear")
	if view.Target != "" {
		t.Fatalf("cleared preference: %+v", view)
	}
}
