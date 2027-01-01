//go:build darwin || linux

package hosted_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	somawire "github.com/cheetahbyte/soma/pkg/wire"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func toolNames(r somawire.Request) []string {
	names := make([]string, len(r.Tools))
	for i, tool := range r.Tools {
		names[i] = tool.Name
	}
	return names
}

func TestPublicClientReadsSavedToolWork(t *testing.T) {
	ctx := testCtx(t)
	content := strings.Repeat("line of a long file\n", 1000)
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.line(somawire.Line{Delta: &somawire.Delta{Kind: string(soma.DeltaThinking), Text: "Look first."}})
			s.toolCall("c1", "read", `{"path":"long.txt"}`)
		default:
			s.answer(fmt.Sprintf("answer %d", n))
		}
	})
	if err := os.WriteFile(filepath.Join(e.workspace, "long.txt"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	host := e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	first := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "r1", Prompt: "Read it", Retain: true, Detail: true}).Run
	var s screen
	if err := s.follow(ctx, c, first.RunID, callosum.After(0), nil); err != nil {
		t.Fatal(err)
	}
	var reasoning, arguments, result string
	for _, f := range s.frames {
		if f.Event == nil {
			continue
		}
		if f.Event.Kind == callosum.EventReasoning {
			reasoning += f.Event.Text
		}
		if d := f.Event.Diagnostic; d != nil && d.Activity != nil && d.Activity.Operation != nil {
			op := d.Activity.Operation
			arguments += op.Arguments
			if op.Result != nil {
				result += op.Result.Content
			}
		}
	}
	if reasoning != "Look first." || arguments != `{"path":"long.txt"}` || !strings.Contains(result, "line of a long file") {
		t.Errorf("live detail = %q, %q, %d result bytes", reasoning, arguments, len(result))
	}
	snap, err := c.Run(ctx, first.RunID)
	if err != nil || strings.Contains(dump(snap), "line of a long file") || strings.Contains(snap.Text, "Look first.") {
		t.Errorf("a snapshot repeats the detail: %v", err)
	}
	second := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "r2", Prompt: "Again", ConversationID: first.ConversationID, Retain: true}).Run
	var s2 screen
	if err = s2.follow(ctx, c, second.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}

	check := func(c *callosum.Client) {
		t.Helper()
		page, readErr := c.Turns(ctx, first.ConversationID, callosum.TurnsOptions{Limit: 1})
		if readErr != nil || len(page.Turns) != 1 || page.Turns[0].RunID != second.RunID || page.Next != 2 {
			t.Fatalf("newest page = %s, %v", dump(page), readErr)
		}
		page, readErr = c.Turns(ctx, first.ConversationID, callosum.TurnsOptions{Limit: 1, Before: page.Next})
		if readErr != nil || len(page.Turns) != 1 || page.Turns[0].RunID != first.RunID || page.Next != 0 {
			t.Fatalf("older page = %s, %v", dump(page), readErr)
		}
		turn := page.Turns[0]
		if !turn.Retained || len(turn.Replies) != 2 || len(turn.Replies[0].Calls) != 1 {
			t.Fatalf("saved work = %s", dump(turn))
		}
		call := turn.Replies[0].Calls[0]
		if call.Tool != "read" || call.Arguments != `{"path":"long.txt"}` || call.Result == nil || !call.Result.Truncated || len(call.Result.Content) >= call.Result.Bytes {
			t.Fatalf("saved call = %s", dump(call))
		}
		full, readErr := c.Operation(ctx, turn.RunID, call.OperationID)
		if readErr != nil || full.Result == nil || full.Result.Truncated || len(full.Result.Content) != call.Result.Bytes {
			t.Fatalf("full result: %v, %d bytes, want %d", readErr, len(full.Result.Content), call.Result.Bytes)
		}
		usage, readErr := c.ContextUsage(ctx, first.ConversationID)
		if readErr != nil || usage.Results == 0 || usage.Calls == 0 || usage.LastRequest == nil || usage.LastRequest.Input != 7 ||
			usage.Bytes != usage.User+usage.Assistant+usage.Calls+usage.Results+usage.Images {
			t.Errorf("context = %s, %v", dump(usage), readErr)
		}
		record, readErr := c.HandoffRecord(ctx, first.ConversationID)
		if readErr != nil || !strings.Contains(record, "Read it") {
			t.Errorf("handoff record = %q, %v", record, readErr)
		}
	}
	check(c)
	if _, err = c.Operation(ctx, first.RunID, "missing"); !callosum.IsCode(err, callosum.CodeUnknownRun) {
		t.Errorf("missing operation = %v", err)
	}
	if _, err = c.Turns(ctx, "ffffffffffffffffffffffffffffffff", callosum.TurnsOptions{}); !callosum.IsCode(err, callosum.CodeUnknownConversation) {
		t.Errorf("missing conversation = %v", err)
	}
	if err = host.stop(); err != nil {
		t.Fatal(err)
	}
	e.serve(e.runtime(runtime.Seams{}))
	check(e.open(ctx, callosum.Options{}))
}

func TestReadOnlyTurnOffersAndRunsNoChangingTool(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("c1", "shell", `{"command":"touch changed"}`)
			return
		}
		s.answer("Only looked.")
	})
	var offered []string
	e.f.request = func(r somawire.Request) { offered = toolNames(r) }
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "ro", Prompt: "Look", ReadOnly: true}).Run
	var s screen
	if err := s.follow(ctx, c, run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	wantScreen(t, &s, run.RunID, "Only looked.", "completed")
	for _, name := range []string{"shell", "write", "edit", "code", "delegate"} {
		if slices.Contains(offered, name) {
			t.Errorf("a read-only turn offers %s", name)
		}
	}
	if _, err := os.Stat(filepath.Join(e.workspace, "changed")); !os.IsNotExist(err) {
		t.Errorf("the refused command ran: %v", err)
	}
	_, err := c.Start(ctx, callosum.StartRequest{RequestID: "ro-mcp", Prompt: "Look", ReadOnly: true, MCPServers: []string{"notes"}})
	wantCode(t, "read-only with MCP", err, callosum.CodeInvalidRequest)
}

func TestPublicQueueKeepsEachMessagesSettings(t *testing.T) {
	ctx := testCtx(t)
	release := make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 && !s.wait(release) {
			return
		}
		s.answer(fmt.Sprintf("answer %d", n))
	})
	offered := make(chan []string, 8)
	e.f.request = func(r somawire.Request) { offered <- toolNames(r) }
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "r1", Prompt: "First"}).Run
	put := func(id, message string, settings callosum.QueueSettings) callosum.QueuedMessage {
		t.Helper()
		m, err := c.Enqueue(ctx, run.ConversationID, callosum.EnqueueRequest{RequestID: id, AfterRunID: run.RunID, Message: message, Settings: settings})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	look := put("q1", "Look", callosum.QueueSettings{ReadOnly: true, Retain: true})
	drop := put("q2", "Drop", callosum.QueueSettings{})
	if again := put("q1", "Look", callosum.QueueSettings{ReadOnly: true, Retain: true}); again.ID != look.ID {
		t.Errorf("a resend queued %s, want %s", again.ID, look.ID)
	}
	_, err := c.Enqueue(ctx, run.ConversationID, callosum.EnqueueRequest{RequestID: "q1", AfterRunID: run.RunID, Message: "Look"})
	wantCode(t, "other settings under one request ID", err, callosum.CodeRequestConflict)
	if _, err = c.EditQueued(ctx, run.ConversationID, look.ID, "Look closer"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.DiscardQueued(ctx, run.ConversationID, drop.ID); err != nil {
		t.Fatal(err)
	}
	_, err = c.EditQueued(ctx, run.ConversationID, drop.ID, "Back")
	wantCode(t, "editing a discarded message", err, callosum.CodeQueueUnavailable)
	close(release)

	var started callosum.QueuedMessage
	for started.RunID == "" {
		queue, readErr := c.Queue(ctx, run.ConversationID)
		if readErr != nil {
			t.Fatal(readErr)
		}
		started = queue.Messages[0]
		time.Sleep(20 * time.Millisecond)
	}
	var s screen
	if err = s.follow(ctx, c, started.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	if first, second := <-offered, <-offered; !slices.Contains(first, "shell") || slices.Contains(second, "shell") {
		t.Errorf("offered tools = %v then %v, want the queued turn read-only", first, second)
	}
	page, err := c.Turns(ctx, run.ConversationID, callosum.TurnsOptions{})
	if err != nil || len(page.Turns) != 2 || page.Turns[1].Prompt != "Look closer" || !page.Turns[1].Retained {
		t.Errorf("turns = %s, %v", dump(page), err)
	}
}

func TestPublicClientStopsOneSubagent(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	e.f.stream = func(s *somaSession) {
		s.start()
		text := dump(s.req)
		switch {
		case !strings.Contains(text, "Root task"):
			s.wait(nil)
		case !strings.Contains(text, `"tool_result"`) && !strings.Contains(text, `"role":"tool"`):
			s.toolCall("d1", "delegate", `{"brief":"Child task"}`)
		default:
			s.answer("root done")
		}
	}
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "root", Prompt: "Root task"}).Run
	wantCode(t, "stopping the root as a subagent", c.StopSubagent(ctx, run.RunID), callosum.CodeUnknownRun)
	child := awaitSubagent(ctx, t, c, run.ConversationID, "running")
	if child.Brief != "Child task" || child.ParentRunID != run.RunID || child.StartedAt.IsZero() {
		t.Errorf("child = %s", dump(child))
	}
	if err := c.StopSubagent(ctx, child.RunID); err != nil {
		t.Fatal(err)
	}
	var s screen
	if err := s.follow(ctx, c, run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	if s.view.Result == nil || s.view.Result.Outcome != "completed" {
		t.Errorf("the parent ended %s, want it completed", dump(s.view.Result))
	}
	if got := awaitSubagent(ctx, t, c, run.ConversationID, "cancelled"); got.RunID != child.RunID {
		t.Errorf("stopped child = %s", dump(got))
	}
	wantCode(t, "stopping it again", c.StopSubagent(ctx, child.RunID), callosum.CodeUnknownRun)
}

func TestPublicClientRunsJobs(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, nil)
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	job, err := c.StartJob(ctx, callosum.StartJobRequest{RequestID: "job", Command: []string{"/bin/sh", "-c", "echo ready; sleep 60"}})
	if err != nil {
		t.Fatal(err)
	}
	var out string
	for from := int64(0); !strings.Contains(out, "ready"); {
		page, readErr := c.JobOutput(ctx, job.ID, from)
		if readErr != nil {
			t.Fatal(readErr)
		}
		out += string(page.Data)
		from = page.Next
		time.Sleep(20 * time.Millisecond)
	}
	if _, err = c.StopJob(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	for {
		jobs, listErr := c.Jobs(ctx)
		if listErr != nil || len(jobs) != 1 || len(jobs[0].Command) != 3 || jobs[0].StartedAt.IsZero() {
			t.Fatalf("jobs = %s, %v", dump(jobs), listErr)
		}
		if !jobs[0].EndedAt.IsZero() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPublicClientUsesRegisteredMCPServers(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("ok")
	})
	var offered []string
	e.f.request = func(r somawire.Request) { offered = toolNames(r) }
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	raw, _ := definition(t, "notes", mcptest.ModeDefault)
	manager, err := rt.AssistantIntegrationManager()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = manager.AddIntegrationDefinition(ctx, raw); err != nil {
		t.Fatal(err)
	}
	c := e.open(ctx, callosum.Options{})
	names, err := c.MCPServers(ctx)
	if err != nil || !slices.Equal(names, []string{"notes"}) {
		t.Fatalf("servers = %v, %v", names, err)
	}
	if tools, checkErr := c.CheckMCPServer(ctx, "notes"); checkErr != nil || len(tools) == 0 {
		t.Errorf("check = %v, %v", tools, checkErr)
	}
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "mcp", Prompt: "Use it", MCPServers: []string{"notes"}}).Run
	var s screen
	if err = s.follow(ctx, c, run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(offered, "mcp_call") {
		t.Errorf("offered = %v, want the MCP tools", offered)
	}
	_, err = c.Start(ctx, callosum.StartRequest{RequestID: "mcp-none", Prompt: "Use it", MCPServers: []string{"absent"}})
	if err == nil {
		t.Error("an unregistered server was accepted")
	}
}

func TestPublicClientUsesAxonMCPServers(t *testing.T) {
	ctx := testCtx(t)
	log := filepath.Join(t.TempDir(), "server.log")
	home := t.TempDir()
	config, err := json.Marshal(map[string]any{"mcpServers": map[string]any{
		"notes": map[string]any{"command": os.Args[0], "env": map[string]string{mcptest.ModeEnv: mcptest.ModeDefault, mcptest.LogEnv: log}},
		"old":   map[string]any{"type": "sse", "url": "https://mcp.example.com/sse"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, "mcp.json"), config, 0o600); err != nil {
		t.Fatal(err)
	}
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("m1", "mcp_call", `{"server":"notes","tool":"echo","arguments":{"text":"hi"}}`)
			return
		}
		s.answer("ok")
	})
	t.Setenv("HOME", t.TempDir())
	e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	if !c.Host().AxonMCP {
		t.Fatal("the host does not report Axon MCP support")
	}
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "axon", Prompt: "Use it", AxonMCP: home}).Run
	var s screen
	if err = s.follow(ctx, c, run.RunID, callosum.After(0), nil); err != nil {
		t.Fatal(err)
	}
	if data, readErr := os.ReadFile(log); readErr != nil || !strings.Contains(string(data), "call:echo") { //nolint:gosec // G304: a test-owned log.
		t.Errorf("server log = %q, %v", data, readErr)
	}
	if !slices.ContainsFunc(s.frames, func(f callosum.Frame) bool {
		return f.Event != nil && f.Event.Diagnostic != nil && f.Event.Diagnostic.Kind == "mcp_unavailable" && f.Event.Diagnostic.Name == "old" && f.Event.Diagnostic.Reason != ""
	}) {
		t.Errorf("frames = %s, want the unusable server reported", dump(s.frames))
	}
}

func TestPairedClientGetsNoTerminalDetail(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, nil)
	h := e.servePersonal()
	phone := remoteClient(t, h.base, e.pairDevice(ctx, "phone"))
	for name, req := range map[string]wire.StartRequest{
		"detail": {RequestID: "a", Prompt: "x", Detail: true}, "read-only": {RequestID: "b", Prompt: "x", ReadOnly: true}, "mcp": {RequestID: "c", Prompt: "x", MCPServers: []string{"n"}},
		"axon": {RequestID: "d", Prompt: "x", AxonMCP: "/axon"},
	} {
		_, err := phone.Start(ctx, req)
		wantCode(t, name, err, wire.CodeInvalidRequest)
	}
	for _, path := range []string{"turns", "context", "handoff", "subagents", "queue"} {
		err := phone.Call(ctx, "GET", "/v1/conversations/ffffffffffffffffffffffffffffffff/"+path, nil, &struct{}{})
		if err == nil || !strings.Contains(err.Error(), "no such endpoint") {
			t.Errorf("a paired client reads %s: %v", path, err)
		}
	}
	for _, path := range []string{"compact", "handoff"} {
		err := phone.Call(ctx, "POST", "/v1/conversations/ffffffffffffffffffffffffffffffff/"+path, []byte(`{}`), &struct{}{})
		if err == nil || !strings.Contains(err.Error(), "no such endpoint") {
			t.Errorf("a paired client posts %s: %v", path, err)
		}
	}
}

func awaitSubagent(ctx context.Context, t *testing.T, c *callosum.Client, conversation, status string) callosum.Subagent {
	t.Helper()
	for {
		children, err := c.Subagents(ctx, conversation)
		if err != nil {
			t.Fatal(err)
		}
		if len(children) == 1 && children[0].Status == status {
			return children[0]
		}
		select {
		case <-ctx.Done():
			t.Fatalf("subagents = %s, want one %s", dump(children), status)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestPublicQueueReachesAWorktreeConversation(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 && !s.wait(gate) {
			return
		}
		s.answer("Done.")
	})
	codingRepo(t, e.workspace)
	rt := e.runtime(runtime.Seams{})
	if _, err := rt.CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	e.serve(rt)
	c := e.open(ctx, callosum.Options{})
	run := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "tree", Prompt: "work", Worktree: true}).Run
	m, err := c.Enqueue(ctx, run.ConversationID, callosum.EnqueueRequest{RequestID: "next", AfterRunID: run.RunID, Message: "more"})
	if err != nil {
		t.Fatal(err)
	}
	close(gate)
	for m.RunID == "" {
		queue, readErr := c.Queue(ctx, run.ConversationID)
		if readErr != nil || len(queue.Messages) != 1 {
			t.Fatalf("queue = %s, %v", dump(queue), readErr)
		}
		m = queue.Messages[0]
		time.Sleep(20 * time.Millisecond)
	}
	var s screen
	if err = s.follow(ctx, c, m.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	wantScreen(t, &s, m.RunID, "Done.", "completed")
}
