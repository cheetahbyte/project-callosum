package main

import (
	"context"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/agentinfo"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
)

const callosumThinking = "Thinking…"

// callosumChild is a delegated run. The host tells neither its task, model,
// nor usage, and no reason when it fails.
type callosumChild struct {
	id, parent string
	number     int // in the order this terminal learned of the children
	lead       bool
	live       bool
	settled    bool
	started    time.Time // when this terminal learned of it
	activity   string
	call       string // the operation that activity shows
	flaw       string // what went wrong in its last finished call, if anything
}

func (c *callosumChild) name() string { return fmt.Sprintf("Child %d", c.number) }

func (r *callosumRun) child(d *client.Diagnostic) *callosumChild {
	for _, c := range r.children {
		if c.id == d.RunID {
			return c
		}
	}
	c := &callosumChild{id: d.RunID, parent: d.ParentRunID, number: len(r.children) + 1, live: true, started: time.Now(), activity: callosumThinking}
	r.children = append(r.children, c)
	return c
}

// childSnapshot catches up after a gap. The host keeps only its latest
// diagnostics, so a child they do not mention may have ended unseen.
func (r *callosumRun) childSnapshot(diagnostics []client.Diagnostic) {
	seen := map[string]bool{}
	for i := range diagnostics {
		seen[diagnostics[i].RunID] = true
		r.childDiagnostic(&diagnostics[i])
	}
	for _, c := range r.children {
		if c.live && !seen[c.id] {
			c.activity, c.call = "Status unknown since reconnecting", ""
		}
	}
	r.reportChildren()
}

// childDiagnostic applies what d says about delegated runs and reports
// whether it said anything. Diagnostics may repeat after a reconnect.
func (r *callosumRun) childDiagnostic(d *client.Diagnostic) bool {
	changed := false
	if d.Delegation != nil && d.Delegation.Phase == "delivered" {
		// The result can arrive before the child's own settlement.
		for _, c := range r.children {
			if c.id == d.Delegation.ChildRunID {
				c.live, changed = false, true
			}
		}
	}
	if d.Kind == "drained" {
		r.endChildren()
		return true
	}
	if d.ParentRunID == "" || d.RunID == "" {
		return changed
	}
	c := r.child(d)
	if c.settled {
		return changed
	}
	switch d.Kind {
	case "child_accepted":
		c.lead = d.AllowDelegation
	case "child_settled", "child_unfinished":
		c.live, c.settled = false, true
		r.childFailure(c, d)
	case "progress":
		c.progress(d)
	}
	return true
}

func (c *callosumChild) progress(d *client.Diagnostic) {
	switch {
	case d.Delegation != nil:
		c.activity, c.call = callosumThinking, ""
		if d.Delegation.Phase == "yielded" {
			c.activity = "Waiting for " + plural(d.Delegation.Outstanding, "agent", "agents")
		}
	case d.ChildTool != nil:
		call := callosumCall{tool: *d.ChildTool}
		if call.tool.Phase == client.ToolFinished {
			c.flaw = ""
			if problem := call.problem(); problem != "" {
				c.flaw = fmt.Sprintf("Its last tool call, %s, went wrong: %s.", call.displayName(), problem)
			}
			if c.call == call.tool.OperationID {
				c.activity, c.call = callosumThinking, ""
			}
			return
		}
		c.activity, c.call = call.displayName(), call.tool.OperationID
	}
}

func (c *callosumCall) displayName() string { return toolDisplayName(c.block().Name) }

// childFailure tells how c failed and where its saved record is. Cancelled
// children follow from another end, which is reported itself.
func (r *callosumRun) childFailure(c *callosumChild, d *client.Diagnostic) {
	after := " after " + plural(d.Requests, "request", "requests")
	var text string
	switch {
	case d.Kind == "child_unfinished":
		text = c.name() + " stopped" + after + " because its work history could not be saved."
	case d.Outcome == "completed", d.Outcome == "cancelled":
		return
	case d.Outcome == "incomplete":
		text = c.name() + " ended incomplete" + after + "."
	default:
		text = c.name() + " " + d.Outcome + after + "."
	}
	if c.flaw != "" {
		text += " " + c.flaw
	}
	text += " Inspect its work with: callosum history " + c.id
	r.emit(core.Event{Kind: core.EvNotice, Text: text})
}

// endChildren forgets the live children of a run that is over or lost.
func (r *callosumRun) endChildren() {
	for _, c := range r.children {
		c.live = false
	}
}

// reportChildren sends the live children if there are any, or were before.
func (r *callosumRun) reportChildren() {
	now := time.Now()
	parents := map[string]bool{}
	for _, c := range r.children {
		parents[c.id] = true
	}
	var agents []terminalapi.HostedAgent
	for _, c := range r.children {
		if !c.live {
			continue
		}
		a := terminalapi.HostedAgent{
			ID: c.id, Name: c.name(), Task: c.activity, Activity: c.activity,
			State: agentinfo.StateWorking, CanDelegate: c.lead, AgeMS: now.Sub(c.started).Milliseconds(),
		}
		if parents[c.parent] {
			a.ParentID = c.parent
		}
		agents = append(agents, a)
	}
	if len(agents) == 0 && !r.childrenShown {
		return
	}
	r.childrenShown = len(agents) > 0
	r.agents(agents)
}

var _ agentLister = (*callosumSession)(nil)

// Agents lists the live children of the active run. The host has no call
// that stops one, so the session does not offer agentControls.
func (s *callosumSession) Agents(context.Context) ([]terminalapi.HostedAgent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Agents, nil
}

func (s *callosumSession) agents(agents []terminalapi.HostedAgent) {
	s.mu.Lock()
	s.state.Agents, s.state.RunningSubagents = agents, len(agents)
	s.mu.Unlock()
	s.send(terminalapi.Notification{Type: "agents_changed", Agents: agents})
}
