package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// errText is err as this command words it: the runtime's path errors name
// the setting a user of this command changes.
func errText(err error) string {
	switch {
	case errors.Is(err, runtime.ErrNoDataDir):
		return "set CALLOSUM_HOME to a private directory"
	case errors.Is(err, runtime.ErrDataDirRelative):
		return "CALLOSUM_HOME must be absolute"
	case errors.As(err, new(*runtime.JobBusyError)):
		return err.Error() + "; stop it through its owning host or wait for it to end; nothing was sent"
	case errors.Is(err, runtime.ErrResponsibilityEnded):
		return "the responsibility has ended and admits no new work; nothing was recorded or sent"
	case errors.Is(err, runtime.ErrWorkspaceBusy):
		return "another Callosum agent run is using this directory; wait for it to finish (ask, steer or a follow-up to that run still work); nothing was sent"
	}
	return err.Error()
}

func notice(errOut io.Writer, e runtime.Event) {
	var b strings.Builder
	switch e.Kind {
	case runtime.EventProgress:
		line(&b, e.Progress)
		if e.ParentRunID != "" && b.Len() > 0 {
			// A delegated run's progress is attributed to it.
			_, _ = io.WriteString(errOut, "child="+e.RunID+" "+b.String())
			return
		}
	case runtime.EventMCPUnavailable:
		if e.MCP.Name != "" {
			_, _ = fmt.Fprintf(&b, "mcp_server=%s state=unavailable reason=%s\n", e.MCP.Name, e.Reason)
		} else {
			_, _ = fmt.Fprintf(&b, "mcp=unavailable reason=%s\n", e.Reason)
		}
	case runtime.EventMCPAttached:
		_, _ = fmt.Fprintf(&b, "mcp_server=%s definition_sha256=%s state=not_started\n", e.MCP.Name, e.MCP.SHA256)
	case runtime.EventGuidance:
		g := e.Guidance
		if g.Loaded {
			_, _ = fmt.Fprintf(&b, "project_guidance=loaded path=%s bytes=%d sha256=%s trust=untrusted\n", g.Path, g.Bytes, g.SHA256)
		} else {
			_, _ = fmt.Fprintf(&b, "project_guidance=skipped path=%s reason=%s\n", g.Path, g.Skipped)
		}
	case runtime.EventSettings:
		_, _ = fmt.Fprintln(&b, settingsLine(*e.Settings))
	case runtime.EventSkill:
		_, _ = fmt.Fprintln(&b, skillLine(*e.Skill))
	case runtime.EventRecovered:
		reportRecovery(&b, *e.Recovery)
	case runtime.EventCommandRecovered:
		r := e.CommandRecovery
		what := "the command was not launched"
		if r.Launch != "not_started" {
			what = "the command may have run: its effects are unknown; verify them before scheduling it again with a new request ID"
		}
		_, _ = fmt.Fprintf(&b, "callosum: recovered earlier automation run %s (request ID %q) as %s, launch %s: %s; nothing was launched or retried\n",
			r.RunID, r.RequestID, r.Disposition, r.Launch, what)
	case runtime.EventRecoveryFailed:
		_, _ = fmt.Fprintf(&b, "callosum: cannot recover earlier run %s: %s\n", e.RunID, e.Reason)
	case runtime.EventAccepted:
		accepted(&b, *e.Accepted, "")
	case runtime.EventProjectSessionEnded:
		_, _ = fmt.Fprintf(&b, "project_session_end=%s run=%s source_run=%s%s\n", e.SessionOutcome, e.Accepted.RunID, e.RunID, projectField(e.Project))
	case runtime.EventProjectSessionStarted:
		_, _ = fmt.Fprintf(&b, "project_session=%s run=%s source_run=%s%s\n", e.Accepted.ConversationID, e.Accepted.RunID, e.RunID, projectField(e.Project))
	case runtime.EventUnknownEffect:
		o := e.Operation
		_, _ = fmt.Fprintf(&b, "callosum: earlier run %s operation %s tool=%s effect=unknown; it may have taken effect, verify before retrying\n", o.RunID, o.OperationID, o.Tool)
	case runtime.EventUnconfirmed:
		o := e.Operation
		_, _ = fmt.Fprintf(&b, "operation=%s tool=%s effect=unknown: confirmation could not be saved; it may have taken effect\n", o.OperationID, o.Tool)
	case runtime.EventChildAccepted:
		c := e.Child
		_, _ = fmt.Fprintf(&b, "delegation child=%s parent=%s depth=%d allow_delegation=%t state=accepted\n",
			e.RunID, e.ParentRunID, c.Depth, c.AllowDelegation)
	case runtime.EventChildSettled:
		c := e.Child
		_, _ = fmt.Fprintf(&b, "delegation child=%s parent=%s state=settled outcome=%s requests=%d", e.RunID, e.ParentRunID, c.Outcome, c.Requests)
		if c.ParentTerminal {
			_, _ = io.WriteString(&b, " parent_terminal=true")
		}
		_, _ = fmt.Fprintln(&b)
	case runtime.EventChildUnfinished:
		_, _ = fmt.Fprintf(&b, "delegation child=%s parent=%s state=unfinished requests=%d: work history could not be saved\n", e.RunID, e.ParentRunID, e.Child.Requests)
	case runtime.EventSubtreeStopped:
		_, _ = fmt.Fprintf(&b, "delegation stop run=%s stopped=%d\n", e.RunID, e.Stopped)
	case runtime.EventDrained:
		if e.Interrupted {
			_, _ = fmt.Fprintf(&b, "drain interrupted stopped=%d\n", e.Stopped)
		} else {
			_, _ = fmt.Fprintln(&b, "drain settled")
		}
	case runtime.EventDraining:
		// Shown by stream, after the root's report.
	case runtime.EventAssistantChatSettled:
		// The hosted parent uses this boundary to close its stream.
	}
	if b.Len() > 0 {
		_, _ = io.WriteString(errOut, b.String())
	}
}

// accepted shows what an admitted turn is and continues.
func accepted(b *strings.Builder, a runtime.Accepted, checkout string) {
	_, _ = fmt.Fprintf(b, "conversation=%s run=%s", a.ConversationID, a.RunID)
	if checkout != "" {
		_, _ = fmt.Fprintf(b, " checkout_b64=%s", base64.StdEncoding.EncodeToString([]byte(checkout)))
	}
	_ = b.WriteByte('\n')
	if a.HandoffOf != "" {
		_, _ = fmt.Fprintf(b, "handoff_of=%s record_bytes=%d\n", a.HandoffOf, a.RecordBytes)
	}
	if a.SwitchedFrom != "" {
		_, _ = fmt.Fprintf(b, "model_switch from=%q\n", a.SwitchedFrom)
	}
	if a.SideOf != "" {
		_, _ = fmt.Fprintf(b, "side_of=%s side_kind=%s\n", a.SideOf, a.SideKind)
	}
	if a.SideKind == runtime.SideFollowUp && a.FollowsRunID == "" {
		_, _ = fmt.Fprintln(b, followUpNotice(a))
	}
	if a.FollowsRunID != "" {
		_, _ = fmt.Fprintf(b, "follows=%s\n", a.FollowsRunID)
	}
}

func followUpNotice(a runtime.Accepted) string {
	return fmt.Sprintf("callosum: conversation %s is working in run %s; this follow-up is answered separately from a snapshot of it, "+
		"and that run is unchanged (to change it: callosum steer %s \"message\")", a.FollowUpOf, a.SideOf, a.SideOf)
}

func reportRecovery(w io.Writer, r runtime.Recovery) {
	_, _ = fmt.Fprintf(w, "callosum: recovered earlier run %s in conversation %s as %s: confirmed %d, unknown %d, not started %d; nothing was resumed\n",
		r.RunID, r.ConversationID, r.Disposition, r.Confirmed, r.Unknown, r.NotStarted)
	for _, c := range r.Calls {
		what := fmt.Sprintf("callosum:   call %d tool=%s", c.Position, c.Tool)
		if c.OperationID != "" {
			what += " operation " + c.OperationID
		}
		if c.Path != "" {
			what += fmt.Sprintf(" path=%q", c.Path)
		}
		switch c.State {
		case runtime.CallUnknown:
			_, _ = fmt.Fprintln(w, what+" effect=unknown: it may have taken effect; it will not be retried")
		default:
			_, _ = fmt.Fprintln(w, what+" not started: it will not be started")
		}
	}
}

// refusal words why the runtime did not admit a request, with the flags
// and commands of this client, and gives the exit status. Resending a
// request that completed is a success.
func refusal(r *runtime.RefusalError) (msg string, code int) {
	code = 1
	switch r.Reason {
	case runtime.RefusedDuplicate:
		if r.Outcome == "completed" {
			code = 0
		}
		msg = fmt.Sprintf("request ID was already accepted as run %s in conversation %s (outcome %s)", r.RunID, r.ConversationID, r.Outcome)
	case runtime.RefusedUnavailable:
		if r.Conversation != "" {
			msg = fmt.Sprintf("cannot continue conversation %s: %v", r.Conversation, errText(r.Err))
		} else {
			msg = fmt.Sprintf("cannot hand off conversation %s: %v", r.HandoffOf, errText(r.Err))
		}
	case runtime.RefusedHandoffLive:
		msg = fmt.Sprintf("cannot hand off conversation %s: it is working in run %s, which may still change it or receive steering: "+
			"wait for it to finish, or change its work with: callosum steer %s \"message\"", r.HandoffOf, r.RunID, r.RunID)
	case runtime.RefusedHandoff:
		msg = handoffRefusal(r)
	case runtime.RefusedConversationLive:
		msg = fmt.Sprintf("cannot start the next turn in conversation %s: it is working in run %s; wait for it to finish", r.Conversation, r.RunID)
	case runtime.RefusedFollowUpOptions:
		msg = fmt.Sprintf("conversation %s is working in run %s, so this message is a follow-up, which is text-only and retains nothing: "+
			"drop the limit, --retain-context, --skill and --mcp-server flags, or change the work with: callosum steer %s \"message\"", r.Conversation, r.RunID, r.RunID)
	case runtime.RefusedFollowUp:
		msg = fmt.Sprintf("cannot follow up during run %s: %v", r.RunID, r.Err)
	case runtime.RefusedAsk:
		msg = fmt.Sprintf("cannot ask during run %s: %v", r.RunID, r.Err)
	case runtime.RefusedEarlierRun:
		msg = fmt.Sprintf("cannot continue conversation %s: earlier run %s: %s", r.Conversation, r.RunID, r.Detail)
	case runtime.RefusedContext:
		what := "cannot continue conversation " + r.Conversation
		if r.Conversation == "" {
			what = "cannot start a conversation"
		}
		if r.GuidanceBytes > 0 {
			what += fmt.Sprintf(" (the context includes %d bytes of project guidance from %s)", r.GuidanceBytes, runtime.GuidanceFile)
		}
		if r.SkillBytes > 0 {
			what += fmt.Sprintf(" (the context includes %d bytes of skills)", r.SkillBytes)
		}
		msg = fmt.Sprintf("%s: %s, or raise --max-context-bytes (at most %d)", what, r.Limit.Error(), inference.MaxContextBytes)
		if r.Conversation != "" {
			msg += fmt.Sprintf("; see what each turn takes with: callosum resume --context %s; or carry its prompts, tool record and latest answer into a new conversation with: "+
				"callosum handoff %s \"prompt\"", r.Conversation, r.Conversation)
		}
	case runtime.RefusedRecord:
		msg = fmt.Sprintf("cannot rebuild conversation %s: %s", r.Conversation, r.Detail)
	default:
		if msg = choiceRefusal(r); msg == "" {
			return r.Error(), code
		}
	}
	return msg + "; nothing was sent", code
}

func handoffRefusal(r *runtime.RefusalError) string {
	src := r.HandoffOf
	switch {
	case r.Handoff != nil && r.Limit != nil:
		s, le := r.Handoff, r.Limit
		what := "the handoff record and prompt"
		var guidance string
		if r.GuidanceBytes > 0 {
			what += ", with project guidance,"
			guidance = fmt.Sprintf(", project guidance %d", r.GuidanceBytes)
		}
		if r.SkillBytes > 0 {
			guidance += fmt.Sprintf(", skills %d", r.SkillBytes)
		}
		return fmt.Sprintf("cannot hand off conversation %s: %s would be %d bytes, over the context limit of %d bytes "+
			"(earlier prompts and steering %d, earlier context %d, tool record %d, latest answer %d, Callosum labels %d, new prompt %d%s); "+
			"a handoff record is never cut: shorten the prompt or raise --max-context-bytes (at most %d)",
			src, what, le.Size, le.Limit, s.Prompts, s.Context, s.Tools, s.Answer, s.Record-s.Prompts-s.Context-s.Tools-s.Answer, r.PromptBytes, guidance, inference.MaxContextBytes)
	case r.RunID != "":
		return fmt.Sprintf("cannot hand off conversation %s: earlier run %s: %s", src, r.RunID, r.Detail)
	case r.Detail != "":
		return fmt.Sprintf("cannot hand off conversation %s: %s", src, r.Detail)
	}
	msg := fmt.Sprintf("cannot hand off conversation %s: %v", src, r.Err)
	if r.Settling {
		msg += "; wait for it to finish"
	}
	return msg
}

// errWrite means output could not be written; nothing more is said.
var errWrite = errors.New("could not write output")

// shown reports err on errOut, worded for this command, and gives the
// exit status of showing saved work.
func shown(err error, errOut io.Writer) int {
	switch {
	case err == nil:
		return 0
	case !errors.Is(err, errWrite):
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
	}
	return 1
}

// inspect lists the saved conversations of the workspace, or shows
// conversation id.
func inspect(rt *runtime.Runtime, id string, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	if id == "" {
		return shown(listConversations(ctx, rt, out, errOut), errOut)
	}
	return shown(showConversation(ctx, rt, id, out), errOut)
}

// listConversations writes the saved conversations of the workspace to
// out, or says on errOut that there are none.
func listConversations(ctx context.Context, rt *runtime.Runtime, out, errOut io.Writer) error {
	rows, err := rt.Conversations(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if _, err := fmt.Fprintf(out, "%s\t%s\t%s\n", row.ID, row.Updated.Format(time.RFC3339), row.State); err != nil {
			return errWrite
		}
	}
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(errOut, "No saved conversations in this workspace.")
	}
	return nil
}

func showConversation(ctx context.Context, rt *runtime.Runtime, id string, out io.Writer) error {
	turns, err := rt.Turns(ctx, id)
	if err != nil {
		return err
	}
	var b strings.Builder
	for _, turn := range turns {
		from := "user"
		if turn.Notification {
			from = "notification"
		}
		_, _ = fmt.Fprintf(&b, "%s: %s\n", from, turn.Prompt)
		for _, s := range turn.Steering {
			kind := "steer"
			if s.Notification {
				kind = "notification"
			}
			_, _ = fmt.Fprintf(&b, "%s [%s]: %s\n", kind, s.State, s.Content)
		}
		_, _ = fmt.Fprintf(&b, "assistant [%s]: %s\n", turn.Outcome, turn.Answer)
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return errWrite
	}
	return nil
}

// contextView prints what a continuation of conversation id would send
// now for its earlier turns, against limit, and what each turn adds. It
// shows metadata only, changes nothing and contacts no model.
func contextView(rt *runtime.Runtime, id string, limit int, out, errOut io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	view, err := rt.Context(ctx, id, limit)
	switch {
	case errors.Is(err, runtime.ErrNoDataDir), errors.Is(err, runtime.ErrDataDirRelative), errors.Is(err, runtime.ErrWorkspaceUnresolved):
		_, _ = fmt.Fprintln(errOut, "callosum:", errText(err))
		return 1
	case err != nil:
		_, _ = fmt.Fprintf(errOut, "callosum: cannot measure conversation %s: %v\n", id, err)
		return 1
	}
	conv, total := view.ConversationID, view.Bytes
	limit = view.Limit
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "conversation=%s context_bytes=%d limit=%d headroom=%d masked=%d masked_bytes=%d\n",
		conv, total, limit, max(limit-total, 0), view.Masked, view.MaskedBytes)
	for i, t := range view.Turns {
		mode := "summary"
		if t.Retained {
			mode = "retained"
		}
		_, _ = fmt.Fprintf(&b, "turn=%d outcome=%s bytes=%d mode=%s unknown=%d masked=%d\n", i+1, t.Outcome, t.Bytes, mode, t.Unknown, t.Masked)
	}
	for i, t := range view.Turns {
		if t.Outcome == runtime.OutcomeUnfinished {
			_, _ = fmt.Fprintf(&b, "note: turn %d is unfinished; if its process has ended, the next durable prompt first records it as interrupted or stopped, which changes its ending note by a few bytes\n", i+1)
		}
	}
	switch relief := view.Relief; {
	case total < limit:
	case relief.Size < limit:
		// The runtime's plan decides; this only words it. A prompt of
		// exactly the remaining headroom may add one more result to the batch.
		_, _ = fmt.Fprintf(&b, "over the limit: the earlier turns take %d of %d bytes; the next continuation masks %d older tool results (%d bytes) and sends context_bytes=%d headroom=%d; "+
			"the originals stay stored and the model can read them back with context_recall\n", total, limit, relief.Results, relief.Bytes, relief.Size, limit-relief.Size)
	default:
		_, _ = fmt.Fprintf(&b, "no headroom: the earlier turns alone take %d of %d bytes, over the limit for any prompt even with every eligible tool result masked (%d bytes then), "+
			"so nothing can be sent as a continuation; to go on, hand it off to a new conversation: callosum handoff %s \"prompt\"\n", total, limit, relief.Size, conv)
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return 1
	}
	return 0
}

func projectField(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf(" project=%q", name)
}
