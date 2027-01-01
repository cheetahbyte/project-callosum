package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

const callosumRoot = "run-one"

func childFrame(cursor uint64, d client.Diagnostic) client.Frame {
	return client.Frame{Cursor: cursor, Event: &client.Event{Kind: client.EventDiagnostic, Diagnostic: &d}}
}

func childAccepted(id, parent string, lead bool) client.Diagnostic {
	return client.Diagnostic{Kind: "child_accepted", RunID: id, ParentRunID: parent, AllowDelegation: lead}
}

func childSettled(id, parent, outcome string, requests int) client.Diagnostic {
	return client.Diagnostic{Kind: "child_settled", RunID: id, ParentRunID: parent, Outcome: outcome, Requests: requests}
}

func childTool(id, parent string, tool client.Tool) client.Diagnostic {
	return client.Diagnostic{Kind: "progress", RunID: id, ParentRunID: parent, ChildTool: &tool}
}

func snapshotFrame(cursor uint64, diagnostics ...client.Diagnostic) client.Frame {
	return client.Frame{Cursor: cursor, Snapshot: &client.Snapshot{
		RunID: callosumRoot, ConversationID: "conv", Status: client.StatusActive, Diagnostics: diagnostics,
	}}
}

type agentsView struct {
	strip, panel, hint, help, status string
	usage                            core.Usage
	session                          string
}

func (c *conversation) agents() agentsView {
	c.t.Helper()
	c.view()
	seen := make(chan agentsView, 1)
	c.s.notes <- terminalapi.Notification{ApplyReply: func() {
		a := c.ui
		v := agentsView{hint: a.hostedAgentsHint(), help: plainText(tui.NewHelp(a.helpKeys()).RenderMenu(120, 100)), usage: a.state.Usage, session: a.state.SessionID}
		a.segments = []string{"subagents"}
		v.status = plainText([]string{a.statusLine(120)})
		v.strip = plainText(tui.StripRows(a.agentStrip(0, "*"), 100, 10))
		if a.agentPanel != nil {
			v.panel = plainText(a.agentPanel.RenderMenu(100, 10))
		}
		seen <- v
	}}
	return callosumReceive(c.t, seen, "agents view")
}

func (c *conversation) awaitAgents(what string, ok func(agentsView) bool) agentsView {
	c.t.Helper()
	var v agentsView
	c.await(what, func(shownView) bool { v = c.agents(); return ok(v) })
	return v
}

func TestCallosumShowsChildrenWhileTheyRun(t *testing.T) {
	h, c := startCallosumConversation(t)
	usage := core.Usage{Input: 7, Output: 3}
	c.s.notes <- terminalapi.Notification{ApplyReply: func() { c.ui.state.Usage, c.ui.state.SessionID = usage, "kept" }}
	h.frames <- childFrame(1, childAccepted("lead", callosumRoot, true))
	h.frames <- childFrame(2, childAccepted("worker", "lead", false))
	h.frames <- childFrame(3, childTool("worker", "lead", client.Tool{OperationID: "t1", Name: "shell", Phase: client.ToolStarted}))
	v := c.awaitAgents("two children", func(v agentsView) bool {
		return strings.Contains(v.status, "2 subagents") && strings.Contains(v.strip, "Bash")
	})
	expectInOrder(t, v.strip, "Child 1", "Child 2")
	if strings.Contains(v.strip, "token") {
		t.Fatalf("the strip reports tokens the host never sent:\n%s", v.strip)
	}
	if v.usage != usage || v.session != "kept" {
		t.Fatalf("children changed the session: usage %+v, session %q", v.usage, v.session)
	}
	h.frames <- childFrame(4, childSettled("worker", "lead", "completed", 2))
	h.frames <- childFrame(5, childSettled("lead", callosumRoot, "completed", 2))
	v = c.awaitAgents("no children", func(v agentsView) bool { return !strings.Contains(v.status, "subagent") })
	if v.strip != "" {
		t.Fatalf("finished children are still shown:\n%s", v.strip)
	}
	if shown := c.view(); shown.status != "working" || strings.Contains(shown.transcript, "Child") {
		t.Fatalf("after the children completed: %+v", shown)
	}
}

func TestCallosumAgentsPanelListsButNeverStops(t *testing.T) {
	h, c := startCallosumConversation(t)
	h.frames <- childFrame(1, childAccepted("child", callosumRoot, false))
	c.awaitAgents("the child", func(v agentsView) bool { return strings.Contains(v.status, "1 subagent") })
	c.say("/agents")
	v := c.agents()
	if !strings.Contains(v.panel, "Child 1") {
		t.Fatalf("/agents does not list the child: %q", v.panel)
	}
	if strings.Contains(v.hint, "ctrl+x") || strings.Contains(v.help, "ctrl+x") {
		t.Fatalf("offers to stop a child: hint %q, help:\n%s", v.hint, v.help)
	}
	before := c.view().transcript
	c.press(tui.Key{Name: "ctrl+x"})
	if got := c.view().transcript; got != before {
		t.Fatalf("Ctrl+X did something:\n%s", got)
	}
	c.press(tui.Key{Name: "esc"})
	if v = c.agents(); v.panel != "" {
		t.Fatal("Esc did not close the panel")
	}
	h.frames <- completed(2)
	c.await("the end", func(v shownView) bool { return v.status == "done" })
	select {
	case id := <-h.cancels:
		t.Fatalf("the panel cancelled %s", id)
	default:
	}
}

func TestCallosumExplainsAFailedChild(t *testing.T) {
	h, c := startCallosumConversation(t)
	code := 2
	h.frames <- childFrame(1, childAccepted("child-a", callosumRoot, false))
	h.frames <- childFrame(2, childTool("child-a", callosumRoot, client.Tool{OperationID: "t1", Name: "shell", Phase: client.ToolFinished, Outcome: "ok", ExitCode: &code}))
	h.frames <- childFrame(3, childSettled("child-a", callosumRoot, "failed", 3))
	h.frames <- childFrame(4, client.Diagnostic{Kind: "child_unfinished", RunID: "child-b", ParentRunID: callosumRoot, Requests: 1})
	h.frames <- childFrame(5, childSettled("child-c", callosumRoot, "cancelled", 1))
	h.frames <- completed(6)
	v := c.await("the end", func(v shownView) bool { return v.status == "done" })
	shown := strings.Join(strings.Fields(v.transcript), " ")
	expectInOrder(t, shown,
		"Child 1 failed after 3 requests.", "Its last tool call, Bash, went wrong: Exit code 2.", "callosum history child-a",
		"Child 2 stopped after 1 request because its work history could not be saved.", "callosum history child-b",
	)
	if strings.Contains(shown, "Child 3") {
		t.Fatalf("a cancelled child is reported as a failure:\n%s", v.transcript)
	}
}

func TestCallosumReconnectRebuildsChildren(t *testing.T) {
	h, c := startCallosumConversation(t)
	h.frames <- childFrame(1, childAccepted("a", callosumRoot, false))
	h.frames <- childFrame(2, childAccepted("b", callosumRoot, false))
	h.frames <- childFrame(3, childAccepted("lost", callosumRoot, false))
	h.frames <- childFrame(4, childSettled("b", callosumRoot, "failed", 1))
	h.frames <- client.Frame{}
	h.frames <- snapshotFrame(90,
		childTool("b", callosumRoot, client.Tool{OperationID: "t0", Name: "read", Phase: client.ToolStarted}),
		childSettled("b", callosumRoot, "failed", 1),
		childSettled("a", callosumRoot, "failed", 4),
		childTool("new", callosumRoot, client.Tool{OperationID: "t1", Name: "grep", Phase: client.ToolStarted}),
	)
	v := c.awaitAgents("the rebuilt children", func(v agentsView) bool { return strings.Contains(v.strip, "Child 4") })
	if !strings.Contains(v.status, "2 subagents") || !strings.Contains(v.strip, "Child 3") || !strings.Contains(v.strip, "Status unknown") {
		t.Fatalf("status %q, strip:\n%s", v.status, v.strip)
	}
	expectInOrder(t, strings.Join(strings.Fields(c.view().transcript), " "), "callosum history b", "callosum history a")

	h.frames <- completed(91)
	c.await("the end", func(v shownView) bool { return v.status == "done" })
	if v = c.agents(); v.strip != "" || strings.Contains(v.status, "subagent") {
		t.Fatalf("children outlived their run: %+v", v)
	}
}

func TestCallosumDeliveredResultEndsAChildOnce(t *testing.T) {
	h, c := startCallosumConversation(t)
	h.frames <- childFrame(1, childAccepted("a", callosumRoot, false))
	c.awaitAgents("the child", func(v agentsView) bool { return strings.Contains(v.status, "1 subagent") })
	var delivered client.Diagnostic // the client does not export the type of its Delegation
	if err := json.Unmarshal([]byte(`{"kind":"progress","run_id":"run-one","delegation":{"phase":"delivered","child_run_id":"a"}}`), &delivered); err != nil {
		t.Fatal(err)
	}
	h.frames <- childFrame(2, delivered)
	c.awaitAgents("its end", func(v agentsView) bool { return !strings.Contains(v.status, "subagent") })
	h.frames <- childFrame(3, childSettled("a", callosumRoot, "failed", 1))
	c.await("the late failure", func(v shownView) bool { return strings.Contains(v.transcript, "Child 1 failed") })
}

func TestCallosumLostRunClearsChildren(t *testing.T) {
	h, c := startCallosumConversation(t)
	h.frames <- childFrame(1, childAccepted("a", callosumRoot, false))
	c.awaitAgents("the child", func(v agentsView) bool { return strings.Contains(v.status, "1 subagent") })
	h.mu.Lock()
	h.gone = true
	h.mu.Unlock()
	h.frames <- client.Frame{}
	c.await("the lost run", func(v shownView) bool { return v.status == "error" })
	if v := c.agents(); strings.Contains(v.status, "subagent") {
		t.Fatalf("a lost run still has children: %q", v.status)
	}
}
