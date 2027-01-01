package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
)

// callosumRun translates the frames of one run. It holds the calls that have
// not ended and, of finished output, only how much of it was sent.
type callosumRun struct {
	send     func(terminalapi.Notification)
	settings func(model, effort string)
	steered  func(ref string)
	agents   func([]terminalapi.HostedAgent)

	mcpUnavailable func(name, reason string)
	attachedMCP    map[string]bool
	missedEvents   bool
	text           int // bytes of the run's text already sent
	open           []*callosumCall
	ended          map[string]bool

	children      []*callosumChild
	childrenShown bool // the last report had live children
}

type callosumCall struct {
	tool           client.Tool
	command, path  string
	stdout, stderr string
	cut            bool
	shown          bool
	finished       bool // ended, but its last output may still follow
}

func callosumEvent(e core.Event) terminalapi.Notification {
	return terminalapi.Notification{Type: "event", Source: "root", Event: &e}
}

func (r *callosumRun) emit(e core.Event) { r.send(callosumEvent(e)) }

// frame reports f. state already includes it.
func (r *callosumRun) frame(f client.Frame, state *client.RunState) {
	if f.Snapshot != nil {
		r.missedEvents = true
		for i := range f.Snapshot.Diagnostics {
			if d := &f.Snapshot.Diagnostics[i]; d.Settings != nil {
				r.diagnostic(d)
			}
		}
		r.childSnapshot(f.Snapshot.Diagnostics)
		for i := range state.Tools {
			r.tool(state.Tools[i].Tool, nil)
		}
		r.flush()
		if len(state.Text) > r.text {
			r.delta(state.Text[r.text:])
		}
		return
	}
	switch e := f.Event; {
	case e.Tool != nil:
		r.tool(*e.Tool, nil)
	case e.Diagnostic != nil:
		r.diagnostic(e.Diagnostic)
	case e.Steering != nil && e.Steering.Phase == "delivered":
		r.flush()
		r.steered(e.Steering.ID)
	default:
		r.flush()
		if e.Kind == client.EventText {
			r.delta(e.Text)
		}
	}
}

func (r *callosumRun) delta(text string) {
	if text == "" {
		return
	}
	r.text += len(text)
	r.emit(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: text}})
}

func (r *callosumRun) diagnostic(d *client.Diagnostic) {
	if r.childDiagnostic(d) {
		r.reportChildren()
	}
	if d.ParentRunID != "" {
		return // a delegated run's own progress
	}
	if st := d.Settings; st != nil {
		r.settings(callosumModelRef(st.Upstream.Value, st.Model.Value), st.Effort.Value)
	}
	if d.Activity != nil && d.Activity.Operation != nil {
		r.tool(d.Activity.Operation.Tool, d.Activity.Operation)
	}
	switch d.Kind {
	case "failure":
		if d.Message != "" {
			r.emit(core.Event{Kind: core.EvNotice, Text: d.Message})
		}
	case "mcp_attached":
		if r.attachedMCP == nil {
			r.attachedMCP = map[string]bool{}
		}
		r.attachedMCP[d.Name] = true
	case "mcp_unavailable":
		r.mcpUnavailable(d.Name, d.Reason)
	case "unknown_effect", "unconfirmed":
		r.emit(core.Event{Kind: core.EvNotice, Text: fmt.Sprintf("It is unknown what %s (operation %s) changed.", d.Tool, d.OperationID)})
	}
}

// tool applies a report about a call. The host sends the call's command or
// path, and its last output, as a separate activity right after the call's
// own start and finish, so both wait for it; a host that sends none gets
// them on the call's next progress report and on the run's next step.
func (r *callosumRun) tool(t client.Tool, act *client.OperationActivity) {
	if t.OperationID == "" || r.ended[t.OperationID] {
		return
	}
	c := r.find(t.OperationID)
	if c == nil {
		c = &callosumCall{}
		r.open = append(r.open, c)
	}
	if !c.finished {
		c.tool = t
		c.finished = t.Phase == client.ToolFinished || t.Phase == client.ToolUnsettled
	}
	if act != nil {
		c.command, c.path = act.Command, act.Path
		c.stdout, c.stderr, c.cut = act.Stdout, act.Stderr, act.PreviewTruncated
	}
	if act != nil || t.Phase != client.ToolStarted {
		r.show(c)
	}
	if c.finished && act != nil {
		r.finish(c)
	}
}

func (r *callosumRun) find(id string) *callosumCall {
	for _, c := range r.open {
		if c.tool.OperationID == id {
			return c
		}
	}
	return nil
}

// flush shows every open call and ends the finished ones, nested calls first.
func (r *callosumRun) flush() {
	for _, c := range slices.Clone(r.open) {
		r.show(c)
	}
	for _, c := range slices.Backward(slices.Clone(r.open)) {
		if c.finished && c.tool.ParentID != "" {
			r.finish(c)
		}
	}
	for _, c := range slices.Clone(r.open) {
		if c.finished {
			r.finish(c)
		}
	}
}

func (r *callosumRun) show(c *callosumCall) {
	if c.shown {
		return
	}
	c.shown = true
	if p := r.find(c.tool.ParentID); p != nil {
		r.show(p)
	}
	r.emit(core.Event{Kind: core.EvToolStart, Call: c.block(), Parent: c.tool.ParentID})
}

func (r *callosumRun) finish(c *callosumCall) {
	if r.ended == nil {
		r.ended = map[string]bool{}
	}
	r.ended[c.tool.OperationID] = true
	r.open = slices.DeleteFunc(r.open, func(o *callosumCall) bool { return o == c })
	call, problem := c.block(), c.problem()
	e := core.Event{
		Kind: core.EvToolEnd, Call: call, Parent: c.tool.ParentID,
		Elapsed: time.Duration(c.tool.ElapsedMS) * time.Millisecond,
		Message: &core.Message{
			Role: core.RoleTool, CallID: call.CallID, ToolName: call.Name, IsError: problem != "",
			Blocks: []core.Block{{Type: core.BlockText, Text: c.output(problem)}},
		},
	}
	switch c.tool.Name {
	case "read", "list", "find", "grep":
		e.Read = problem == ""
	}
	if p := c.tool.ChangedPath; p != "" {
		e.Change = &core.FileChange{Path: p, LineCountsUnknown: true}
	}
	r.emit(e)
}

// callosumToolNames are the Axon tools that show a Callosum tool's calls.
var callosumToolNames = map[string]string{"shell": "bash", "list": "ls", "code": "codemode"}

func (c *callosumCall) block() *core.Block {
	b := &core.Block{Type: core.BlockToolCall, CallID: c.tool.OperationID, Name: c.tool.Name}
	if name, ok := callosumToolNames[b.Name]; ok {
		b.Name = name
	}
	args := map[string]string{}
	for k, v := range map[string]string{"command": c.command, "path": c.path, "description": c.tool.MCPTool} {
		if v != "" {
			args[k] = v
		}
	}
	if args["path"] == "" && c.tool.ChangedPath != "" {
		args["path"] = c.tool.ChangedPath
	}
	if len(args) > 0 {
		b.Args, _ = json.Marshal(args)
	}
	return b
}

// problem says how the call went wrong, or "".
func (c *callosumCall) problem() string {
	t := &c.tool
	switch {
	case t.Phase == client.ToolUnsettled:
		return "The outcome of this call is unknown."
	case t.ExitCode != nil && *t.ExitCode != 0:
		return fmt.Sprintf("Exit code %d", *t.ExitCode)
	case t.ShellStatus != "" && t.ShellStatus != "exited":
		return "Command ended: " + t.ShellStatus
	case t.Outcome != "" && t.Outcome != "ok":
		return "Call ended: " + t.Outcome
	}
	return ""
}

func (c *callosumCall) output(problem string) string {
	var parts []string
	for _, p := range []string{c.stdout, c.stderr} {
		if p = strings.TrimRight(p, "\n"); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) > 0 && c.cut {
		parts = append(parts, "[output shortened by Callosum]")
	}
	if problem != "" {
		parts = append(parts, problem)
	}
	return strings.Join(parts, "\n")
}

// end reports the run's final answer and returns how its operation finished.
func (r *callosumRun) end(state *client.RunState) (string, *terminalapi.Error) {
	r.flush()
	res := state.Result
	if res == nil {
		return "failed", &terminalapi.Error{Code: "unknown", Message: "the host did not record how the run ended"}
	}
	outcome, stop, err := callosumOutcome(res)
	answer := state.Text
	if n := len(res.CommentaryEnds); n > 0 {
		if at := res.CommentaryEnds[n-1]; at >= 0 && at <= len(answer) {
			answer = answer[at:]
		}
	}
	m := &core.Message{Role: core.RoleAssistant, StopReason: stop, Blocks: []core.Block{{Type: core.BlockText, Text: answer}}}
	if u := res.Usage; u != nil {
		m.Usage = &core.Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
		if u.Cost != nil {
			m.Usage.Cost = *u.Cost
		}
	}
	r.emit(core.Event{Kind: core.EvAssistant, Message: m})
	return outcome, err
}

func callosumOutcome(res *client.Result) (string, core.StopReason, *terminalapi.Error) {
	switch res.Outcome {
	case "completed":
		return "completed", core.StopEnd, nil
	case "cancelled", "stopped":
		return "aborted", core.StopAborted, nil
	}
	err := &terminalapi.Error{Code: res.Outcome, Message: "the Callosum run ended as " + res.Outcome}
	switch {
	case res.Failure != nil && res.Failure.Message != "":
		err.Message = res.Failure.Message
	case res.Outcome == "interrupted":
		err.Message = "the Callosum host stopped before the run ended; check its work before retrying"
	case res.FinishReason != "":
		err.Message += " (" + res.FinishReason + ")"
	}
	return "failed", core.StopError, err
}
