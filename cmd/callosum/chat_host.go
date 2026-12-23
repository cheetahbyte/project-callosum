package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/terminal"
)

func chatHost(rt *runtime.Runtime, dir string) (*client.Client, string, error) {
	return conversationHost(context.Background(), rt, dir, "")
}

func conversationHost(ctx context.Context, rt *runtime.Runtime, dir, conversation string) (*client.Client, string, error) {
	workspace, err := rt.Workspace()
	if err != nil {
		return nil, "", err
	}
	switch {
	case dir == "":
		return nil, "", runtime.ErrNoDataDir
	case !filepath.IsAbs(dir):
		return nil, "", runtime.ErrDataDirRelative
	}
	if conversation != "" {
		call, stop := context.WithTimeout(ctx, inspectTimeout)
		defer stop()
		origin, placementErr := rt.PlacedConversationOrigin(call, conversation)
		if placementErr != nil && !errors.Is(placementErr, runtime.ErrConversationNotFound) {
			return nil, "", fmt.Errorf("cannot continue conversation %s: %w; nothing was sent", conversation, placementErr)
		}
		if origin != "" {
			workspace = origin
		}
	}
	path, err := defaultSocket(dir, workspace)
	if err != nil {
		return nil, "", err
	}
	return client.New(path), workspace, nil
}

func chatRequest(req runtime.Request, workspace string, timeout time.Duration) wire.StartRequest {
	id := req.RequestID
	if id == "" {
		id = rand.Text()
	}
	return wire.StartRequest{
		RequestID: id, Prompt: req.Prompt, Workspace: workspace, TimeoutMS: timeout.Milliseconds(),
		ConversationID: req.Conversation, NextTurn: &req.NextTurn, AskDuring: req.AskDuring, FollowUpDuring: req.FollowUpDuring, HandoffOf: req.HandoffOf,
		Upstream: req.Model.Upstream, Model: req.Model.Model, Effort: req.Model.Effort,
		MaxRequests: req.Model.Budget.MaxRequests, MaxCalls: req.Model.Budget.MaxCalls, MaxContextBytes: req.MaxContextBytes,
		Retain: req.Retain, Skills: req.Skills, Attachments: req.Attachments, MCPServerFile: req.MCPServerFile,
		Name: req.Name, Worktree: req.Placement.Worktree, Revision: req.Placement.Revision, Branch: req.Placement.Branch, Machine: req.Machine,
	}
}

// hostedTurn submits once and observes once. Only an explicit interrupt sends
// Cancel, even if a disconnect arrives while the host is admitting the run.
func hostedTurn(ctx context.Context, c *client.Client, req wire.StartRequest, accepted func(wire.StartResponse), frame func(wire.Frame) error) error {
	return hostedTurnWithStart(ctx, c, req.RequestID, func(call context.Context) (wire.StartResponse, error) { return c.Start(call, req) }, accepted, frame)
}

func hostedTurnWithStart(ctx context.Context, c *client.Client, requestID string, submit func(context.Context) (wire.StartResponse, error), accepted func(wire.StartResponse), frame func(wire.Frame) error) error {
	observe, closeObservation := context.WithCancelCause(context.WithoutCancel(ctx))
	defer closeObservation(nil)
	noDetach := context.AfterFunc(ctx, func() {
		if !errors.Is(context.Cause(ctx), terminal.ErrInterruptRun) {
			closeObservation(ctx.Err())
		}
	})
	defer noDetach()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	call, release := context.WithTimeout(observe, hostCallTimeout)
	start, err := submit(call)
	release()
	if err != nil {
		var refused *client.Error
		if errors.Is(err, client.ErrUnavailable) || errors.As(err, &refused) {
			return err
		}
		return fmt.Errorf("submission outcome is unknown (request=%s): %w; check host status before sending anything again", requestID, err)
	}
	id := start.Run.RunID
	if id == "" {
		return fmt.Errorf("host did not identify the accepted run (request=%s)", requestID)
	}
	stop := context.AfterFunc(ctx, func() {
		if !errors.Is(context.Cause(ctx), terminal.ErrInterruptRun) {
			return
		}
		call, release := context.WithTimeout(observe, hostCallTimeout)
		defer release()
		if _, cancelErr := c.Cancel(call, id); cancelErr != nil {
			closeObservation(fmt.Errorf("could not confirm cancellation of run %s: %w", id, cancelErr))
		}
	})
	defer stop()
	accepted(start)
	var cursor uint64
	err = c.Observe(observe, id, client.After(0), func(f wire.Frame) error {
		cursor = f.Cursor
		return frame(f)
	})
	if err != nil {
		if cause := context.Cause(observe); cause != nil {
			err = cause
		}
		return fmt.Errorf("stopped observing run %s: %w; check it with: callosum host attach --after %d %s", id, err, cursor, id)
	}
	return nil
}

// A short ID and the full ID identify the same submission, including
// when the primary turn finishes between a follow-up and its replay.
func canonicalChat(rt *runtime.Runtime, id string) string {
	if id == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), inspectTimeout)
	defer cancel()
	if full, err := rt.ResolveConversation(ctx, id); err == nil {
		return full
	}
	return id // the owner reports any refusal
}

func hostedChatCommand(rt *runtime.Runtime, req runtime.Request, timeout time.Duration, out, diag io.Writer) int {
	req.Conversation = canonicalChat(rt, req.Conversation)
	c, workspace, err := conversationHost(context.Background(), rt, dataDir(), req.Conversation)
	if err != nil {
		_, _ = fmt.Fprintln(diag, "callosum:", errText(err))
		return 1
	}
	defer c.CloseIdleConnections()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, interrupt := context.WithCancelCause(ctx)
	defer interrupt(nil)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			interrupt(terminal.ErrInterruptRun)
		case <-ctx.Done():
		}
	}()
	var code int
	var concluded bool
	finish := func(id string, result *wire.Result, saved bool) {
		if result != nil && !concluded {
			hostReport(diag, id, result, saved)
			code, concluded = outcomeStatus(result.Outcome), true
		}
	}
	var runID string
	req.AskDuring = canonicalAskRun(ctx, rt, req.AskDuring)
	request := chatRequest(req, workspace, timeout)
	err = hostedTurn(ctx, c, request, func(start wire.StartResponse) {
		s := start.Run
		runID = s.RunID
		chatAccepted(diag, req, request.RequestID, start)
	}, func(f wire.Frame) error {
		var text string
		if s := f.Snapshot; s != nil {
			text = s.Text
			snapshotDiagnosticLines(diag, s)
			finish(s.RunID, s.Result, s.Saved)
		} else {
			e := f.Event
			switch e.Kind {
			case wire.EventSteering:
				eventLine(diag, *e)
				s := e.Steering
				var b strings.Builder
				line(&b, inference.Event{Kind: inference.EventSteering, Steering: inference.SteeringInfo{Phase: inference.SteeringPhase(s.Phase), ID: s.ID, RequestID: s.RequestID, Position: s.Position, Tool: s.Tool}})
				_, _ = io.WriteString(diag, b.String())
			case wire.EventText:
				text = e.Text
			case wire.EventOutcome:
				finish(runID, e.Result, false)
			case wire.EventDiagnostic:
				if d := e.Diagnostic; d != nil && d.Kind == string(runtime.EventDraining) {
					finish(runID, d.Result, false)
				}
				eventLine(diag, *e)
			default:
				eventLine(diag, *e)
			}
		}
		if text != "" {
			_, writeErr := io.WriteString(out, text)
			return writeErr
		}
		return nil
	})
	if err != nil {
		_, _ = fmt.Fprintln(diag, "callosum:", chatError(err))
		if hostErr, ok := errors.AsType[*client.Error](err); ok && hostErr.Code == wire.CodeInvalidConfiguration {
			return 2
		}
		return 1
	}
	return code
}

// Aliases of the same saved run need the same submission identity.
func canonicalAskRun(ctx context.Context, rt *runtime.Runtime, runID string) string {
	if runID == "" {
		return ""
	}
	call, stop := context.WithTimeout(ctx, inspectTimeout)
	defer stop()
	if rec, err := rt.RunRecord(call, runID); err == nil {
		return rec.RunID
	}
	return runID
}

func chatError(err error) string {
	if e, ok := errors.AsType[*client.Error](err); ok {
		switch e.Code {
		case wire.CodeRequestConflict:
			return "the request ID was already used for other input; nothing was sent"
		case wire.CodeBusy:
			return errText(runtime.ErrWorkspaceBusy)
		default:
		}
	}
	return errText(err)
}

func chatAccepted(diag io.Writer, req runtime.Request, requestID string, start wire.StartResponse) {
	s := start.Run
	if start.Duplicate && s.Result != nil && req.HandoffOf != "" {
		_, _ = fmt.Fprintf(diag, "request ID was already accepted as run %s in conversation %s (outcome %s); nothing was sent\n", s.RunID, s.ConversationID, s.Result.Outcome)
		return
	}
	_, _ = fmt.Fprintf(diag, "conversation=%s run=%s request=%s duplicate=%t", s.ConversationID, s.RunID, requestID, start.Duplicate)
	if req.Placement.Worktree && s.Workspace != "" {
		_, _ = fmt.Fprintf(diag, " checkout_b64=%s", base64.StdEncoding.EncodeToString([]byte(s.Workspace)))
	}
	_, _ = fmt.Fprintln(diag)
	if s.HandoffOf != "" {
		_, _ = fmt.Fprintf(diag, "handoff_of=%s record_bytes=%d\n", s.HandoffOf, s.RecordBytes)
	}
	if s.SwitchedFrom != "" {
		_, _ = fmt.Fprintf(diag, "model_switch from=%q\n", s.SwitchedFrom)
	}
	if s.FollowsRunID != "" {
		_, _ = fmt.Fprintf(diag, "follows=%s\n", s.FollowsRunID)
	}
	if s.SideOf != "" {
		_, _ = fmt.Fprintf(diag, "side_of=%s side_kind=%s\n", s.SideOf, s.SideKind)
	}
	if start.Duplicate {
		_, _ = fmt.Fprintf(diag, "callosum: this request ID was already accepted as run %s; nothing new was sent\n", s.RunID)
	}
	if s.SideKind == runtime.SideFollowUp {
		_, _ = fmt.Fprintln(diag, followUpNotice(runtime.Accepted{SideOf: s.SideOf, RunID: s.RunID, FollowUpOf: req.Conversation}))
	}
}

// hostedTerminal keeps read-only inspection, settings and explicit user jobs
// local but sends all chat writes to the host of the selected workspace.
type hostedTerminal struct{ *inProcess }

func (p *hostedTerminal) Send(ctx context.Context, turn terminal.Turn, observe func(terminal.Event)) (terminal.Result, error) {
	var res terminal.Result
	c, workspace, err := conversationHost(ctx, p.runtime(turn.Workspace), p.dataDir, turn.Conversation)
	if err != nil {
		return res, err
	}
	defer c.CloseIdleConnections()
	req := runtime.Request{Prompt: turn.Prompt, Conversation: turn.Conversation, FollowUpDuring: turn.FollowUpRun, HandoffOf: turn.HandoffOf,
		Model:    inference.Config{Upstream: turn.Upstream, Model: turn.Model, Effort: turn.Effort},
		NextTurn: turn.Conversation != "" && turn.FollowUpRun == "" && (turn.Upstream != "" || turn.Model != ""),
	}
	if turn.Skill != "" {
		req.Skills = []string{turn.Skill}
	}
	if turn.FollowUpRun == "" {
		req.MCPServerFile = p.mcpFile
		req.Model.Budget = inference.Budget{MaxRequests: turn.Budget.MaxRequests, MaxCalls: turn.Budget.MaxCalls}
	}
	view := &turnView{observe: observe, pinned: turn.FollowUpRun != ""}
	err = hostedTurn(ctx, c, chatRequest(req, workspace, turn.Budget.Timeout), func(start wire.StartResponse) {
		s := start.Run
		view.accepted(runtime.Accepted{RunID: s.RunID, ConversationID: s.ConversationID, SideOf: s.SideOf, SideKind: s.SideKind, FollowUpOf: turn.Conversation, HandoffOf: s.HandoffOf, SwitchedFrom: s.SwitchedFrom})
	}, view.hostedFrame)
	var refused *client.Error
	if turn.FollowUpRun != "" && view.res.Run == "" && errors.As(err, &refused) {
		view.notice("callosum: " + err.Error())
		return view.res, terminal.ErrUnsendable
	}
	return view.res, err
}

func (v *turnView) hostedFrame(f wire.Frame) error {
	var result *wire.Result
	if s := f.Snapshot; s != nil {
		if s.Text != "" {
			v.observe(terminal.Event{Kind: terminal.EventText, Text: s.Text})
		}
		for _, d := range s.Diagnostics {
			terminalDiagnostic(v, &d)
		}
		result = s.Result
	} else {
		e := f.Event
		switch e.Kind {
		case wire.EventText:
			v.observe(terminal.Event{Kind: terminal.EventText, Text: e.Text})
		case wire.EventState:
			v.observe(terminal.Event{Kind: terminal.EventProgress, State: e.State})
		case wire.EventRequest:
			v.observe(terminal.Event{Kind: terminal.EventProgress, Request: e.Request.Number})
		case wire.EventTool:
			t := e.Tool
			if t.MCPStatus != "" {
				v.notice("tool=" + t.Name + toolDetail(inference.ToolInfo{MCPStatus: t.MCPStatus, MCPTool: t.MCPTool}))
			}
			v.observe(terminal.Event{Kind: terminal.EventProgress, Tool: t.Name, Outcome: t.Outcome, ShellStatus: t.ShellStatus, ExitCode: t.ExitCode})
		case wire.EventDiagnostic:
			terminalDiagnostic(v, e.Diagnostic)
		case wire.EventOutcome:
			result = e.Result
		default:
		}
	}
	if r := result; r != nil {
		v.res.Outcome, v.res.Elapsed, v.res.Tokens = r.Outcome, (time.Duration(r.ElapsedMS) * time.Millisecond).String(), "unknown"
		if r.Usage != nil {
			v.res.Tokens = fmt.Sprintf("%d in, %d out", r.Usage.Input, r.Usage.Output)
		}
		if r.Failure != nil {
			v.notice("callosum: " + r.Failure.Message)
		}
	}
	return nil
}
