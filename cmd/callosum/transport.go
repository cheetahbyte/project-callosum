package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

// inProcess is the transport of the interactive session: it performs
// turns, inspections and steering on the runtime in this process and
// renders the runtime's typed events and results for the session. It
// starts no process, parses no text and uses the runtime's default tools.
type inProcess struct {
	dataDir string              // the data directory of the history and the user settings
	home    string              // the home directory with the user's skills, or ""
	env     func(string) string // the environment defaults of the settings
	mcpFile string              // explicit definition, ordinary turns only
}

// Send implements terminal.Transport.
func (p *inProcess) Send(ctx context.Context, turn terminal.Turn, observe func(terminal.Event)) (terminal.Result, error) {
	// The runtime resolves the settings and names one a turn lacks:
	// inspection and steering contact no model.
	req := runtime.Request{
		Prompt: turn.Prompt, Conversation: turn.Conversation, FollowUpDuring: turn.FollowUpRun, HandoffOf: turn.HandoffOf,
		Model:    inference.Config{Upstream: turn.Upstream, Model: turn.Model, Effort: turn.Effort},
		NextTurn: turn.Conversation != "" && turn.FollowUpRun == "" && (turn.Upstream != "" || turn.Model != ""),
	}
	if turn.Skill != "" {
		req.Skills = []string{turn.Skill}
	}
	timeout := defaultTimeout
	if turn.FollowUpRun == "" { // a follow-up takes no limits or server
		req.MCPServerFile = p.mcpFile
		req.Model.Budget = inference.Budget{MaxRequests: turn.Budget.MaxRequests, MaxCalls: turn.Budget.MaxCalls}
		if turn.Budget.Timeout > 0 {
			timeout = turn.Budget.Timeout
		}
	}
	// Cancelling ctx is the request to stop; the timeout bounds the run
	// and every run it delegates to.
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	v := &turnView{observe: observe, pinned: turn.FollowUpRun != ""}
	result, err := p.runtime(turn.Workspace).Run(ctx, req, v.event)
	if refused, ok := errors.AsType[*runtime.RefusalError](err); ok {
		msg, _ := refusal(refused)
		if turn.FollowUpRun != "" {
			v.notice("callosum: " + msg)
			return v.res, terminal.ErrUnsendable
		}
		return v.res, errors.New(msg)
	}
	if busy, ok := errors.AsType[*runtime.JobBusyError](err); ok {
		return v.res, jobBusy(busy)
	}
	if err != nil && result.RunID == "" {
		return v.res, errors.New(errText(err)) // nothing started
	}
	if err != nil {
		v.notice("callosum: " + errText(err))
	}
	v.conclude(result)
	return v.res, nil
}

// Inspect implements terminal.Transport.
func (p *inProcess) Inspect(ctx context.Context, workspace string, what terminal.Inspection, out, diag io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	rt := p.runtime(workspace)
	var err error
	switch {
	case what.Context:
		// contextView reports its own failures on diag.
		_ = contextView(rt, what.Conversation, inference.MaxContextBytes, out, diag)
	case what.Run != "" || what.Path != "":
		err = writeWork(ctx, rt, what.Run, what.Path, out, diag)
	case what.Conversation != "":
		err = showConversation(ctx, rt, what.Conversation, out)
	default:
		err = listConversations(ctx, rt, out, diag)
	}
	if err != nil {
		return errors.New(errText(err))
	}
	return nil
}

// Steer implements terminal.Transport.
func (p *inProcess) Steer(ctx context.Context, workspace, run, message string, diag io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, inspectTimeout)
	defer cancel()
	rec, err := p.runtime(workspace).Steer(ctx, run, message, "")
	if err != nil {
		return fmt.Errorf("cannot steer run %s: %s; nothing was recorded", run, errText(err))
	}
	reportSteering(diag, rec)
	return nil
}

// turnView renders the runtime's events of one turn as the session's. The
// runtime calls event one at a time.
type turnView struct {
	observe   func(terminal.Event)
	pinned    bool // the turn was sent as a question about a working run
	res       terminal.Result
	settings  *runtime.Settings
	concluded bool // the root's result was shown
}

func (v *turnView) notice(text string) {
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		v.observe(terminal.Event{Kind: terminal.EventNotice, Text: line})
	}
}

func (v *turnView) event(e runtime.Event) {
	switch {
	case e.Kind == runtime.EventGuidance && e.Guidance.Skipped == "absent":
		// A workspace without optional instructions needs no terminal notice.
		return
	case e.Kind == runtime.EventSettings:
		if e.ParentRunID == "" {
			v.settings = e.Settings
		}
	case e.Kind == runtime.EventAccepted:
		v.accepted(*e.Accepted)
	case e.Kind == runtime.EventProgress && e.ParentRunID == "" && v.progress(e.Progress):
	case e.Kind == runtime.EventDraining:
		// The root's result is final; only its descendants go on.
		v.conclude(*e.Result)
		v.notice(fmt.Sprintf("drain outstanding=%d", e.Outstanding))
	default:
		var b strings.Builder
		notice(&b, e)
		if b.Len() > 0 {
			v.notice(b.String())
		}
	}
}

// accepted reports the admitted turn. A side run is saved apart from the
// conversation it is about, so it never becomes the session's conversation.
func (v *turnView) accepted(a runtime.Accepted) {
	if s := v.settings; s != nil {
		v.notice(fmt.Sprintf("model %q/%q · effort %s", s.Upstream.Value, s.Model.Value, s.Effort.Value))
	}
	v.res.Run = a.RunID
	if a.SideOf != "" {
		v.observe(terminal.Event{Kind: terminal.EventProgress, Run: a.RunID})
		if !v.pinned && a.SideKind == runtime.SideFollowUp {
			// A prompt found its conversation working elsewhere.
			v.notice(followUpNotice(a))
		}
		return
	}
	v.res.Conversation = a.ConversationID
	v.observe(terminal.Event{Kind: terminal.EventProgress, Conversation: a.ConversationID, Run: a.RunID})
	if a.HandoffOf != "" {
		text := fmt.Sprintf("new conversation %s from a handoff record of %s", a.ConversationID, a.HandoffOf)
		if a.SwitchedFrom != "" {
			text += fmt.Sprintf(" · model switched from %q", a.SwitchedFrom)
		}
		v.notice(text)
	}
}

// progress shows the progress of the turn's own run that the session
// tracks, and reports whether e was such progress.
func (v *turnView) progress(e inference.Event) bool {
	switch {
	case e.Kind == inference.EventText:
		v.observe(terminal.Event{Kind: terminal.EventText, Text: e.Text})
	case e.Kind == inference.EventStarted:
		v.observe(terminal.Event{Kind: terminal.EventProgress, Run: e.Run.RunID})
	case e.Kind == inference.EventRequest:
		v.observe(terminal.Event{Kind: terminal.EventProgress, Request: e.Request.Number})
	case e.Kind == inference.EventTool:
		if e.Tool.MCPStatus != "" {
			v.notice("tool=" + e.Tool.Name + toolDetail(e.Tool))
		}
		t := e.Tool
		v.observe(terminal.Event{Kind: terminal.EventProgress, Tool: t.Name, Outcome: string(t.Outcome), ShellStatus: t.ShellStatus, ExitCode: t.ExitCode})
	case e.Kind == inference.EventState:
		v.observe(terminal.Event{Kind: terminal.EventProgress, State: string(e.State)})
	case e.Kind == inference.EventDelegation && e.Delegation.Phase == inference.DelegationYielded:
		v.observe(terminal.Event{Kind: terminal.EventProgress, State: string(inference.StateIdle)})
	default:
		return false
	}
	return true
}

// conclude shows how the turn's own run ended, once.
func (v *turnView) conclude(r inference.Result) {
	if v.concluded {
		return
	}
	v.concluded = true
	if r.Unstreamed != "" {
		v.observe(terminal.Event{Kind: terminal.EventText, Text: r.Unstreamed})
	}
	if r.Failure != nil {
		v.notice("callosum: " + r.Failure.Error())
	}
	v.res.Run, v.res.Outcome, v.res.Elapsed, v.res.Tokens = r.RunID, string(r.Outcome), r.Elapsed.String(), "unknown"
	if u := r.Usage; u != nil {
		v.res.Tokens = fmt.Sprintf("%d in, %d out", u.Input, u.Output)
	}
}
