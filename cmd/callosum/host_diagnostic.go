package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func snapshotDiagnosticLines(out io.Writer, s *wire.Snapshot) {
	for _, d := range s.Diagnostics {
		diagnosticLine(out, &d)
	}
}

func terminalDiagnostic(v *turnView, d *wire.Diagnostic) {
	if d == nil || runtime.EventKind(d.Kind) == runtime.EventGuidance && d.Reason == "absent" {
		return
	}
	if s := d.Settings; s != nil && d.ParentRunID == "" {
		v.notice(fmt.Sprintf("model %q/%q · effort %s", s.Upstream.Value, s.Model.Value, s.Effort.Value))
		return
	}
	var b strings.Builder
	diagnosticLine(&b, d)
	if b.Len() > 0 {
		v.notice(b.String())
	}
}

func diagnosticLine(out io.Writer, d *wire.Diagnostic) {
	if d == nil {
		return
	}
	if info := d.Delegation; info != nil {
		var b strings.Builder
		if d.ParentRunID != "" {
			_, _ = fmt.Fprintf(&b, "child=%s ", d.RunID)
		}
		line(&b, inference.Event{Kind: inference.EventDelegation, Delegation: inference.DelegationInfo{Phase: inference.DelegationPhase(info.Phase), ChildRunID: info.ChildRunID, RequestID: info.RequestID, Superseded: info.Superseded, Outstanding: info.Outstanding}})
		_, _ = io.WriteString(out, b.String())
		return
	}
	if d.ChildRequest != "" {
		_, _ = fmt.Fprintf(out, "child=%s run=%s request=%s initiator=delegation provider=soma\n", d.RunID, d.RunID, d.ChildRequest)
		return
	}
	if d.ChildTool != nil {
		_, _ = fmt.Fprintf(out, "child=%s ", d.RunID)
		eventLine(out, wire.Event{Kind: wire.EventTool, Tool: d.ChildTool})
		return
	}
	e := runtime.Event{Kind: runtime.EventKind(d.Kind), RunID: d.RunID, ParentRunID: d.ParentRunID, Reason: d.Reason,
		Outstanding: d.Outstanding, Stopped: d.Stopped, Interrupted: d.Interrupted}
	switch e.Kind {
	case runtime.EventSettings:
		if s := d.Settings; s != nil {
			_, _ = fmt.Fprintf(out, "settings endpoint_source=%s upstream=%q upstream_source=%s model=%q model_source=%s effort=%s effort_source=%s\n", s.EndpointSource, s.Upstream.Value, s.Upstream.Source, s.Model.Value, s.Model.Source, s.Effort.Value, s.Effort.Source)
		}
		return
	case runtime.EventSkill:
		if s := d.Skill; s != nil {
			e.Skill = &runtime.ActiveSkill{Name: s.Name, Source: s.Source, Path: s.Path, Bytes: s.Bytes, SHA256: s.SHA256}
		} else {
			return
		}
	case "context":
		if c := d.Context; c != nil {
			_, _ = fmt.Fprintf(out, "context_masked request=%s results=%d bytes=%d context_bytes=%d limit=%d headroom=%d\n", c.RequestID, c.Masked, c.MaskedBytes, c.ContextBytes, c.Limit, max(c.Limit-c.ContextBytes, 0))
		}
		return
	case "activity":
		if os.Getenv(activityEnv) == "stderr" {
			hostedActivityLine(out, d)
		}
		return
	case runtime.EventGuidance:
		e.Guidance = &runtime.Guidance{Path: d.Path, Loaded: d.Loaded, Bytes: d.Bytes, SHA256: d.SHA256, Skipped: d.Reason}
	case runtime.EventMCPAttached:
		e.MCP = &runtime.MCPAttachment{Name: d.Name, SHA256: d.SHA256}
	case runtime.EventRecovered:
		e.Recovery = &runtime.Recovery{RunID: d.RunID, ConversationID: d.ConversationID, Disposition: d.Outcome, Confirmed: d.Confirmed, Unknown: d.Unknown, NotStarted: d.NotStarted}
	case runtime.EventUnknownEffect, runtime.EventUnconfirmed:
		e.Operation = &runtime.Operation{RunID: d.RunID, OperationID: d.OperationID, Tool: d.Tool}
	case runtime.EventChildAccepted, runtime.EventChildSettled, runtime.EventChildUnfinished:
		e.Child = &runtime.Child{Depth: d.Depth, AllowDelegation: d.AllowDelegation, Outcome: d.Outcome, Requests: d.Requests, ParentTerminal: d.ParentTerminal}
	case runtime.EventDraining:
		_, _ = fmt.Fprintf(out, "drain outstanding=%d\n", d.Outstanding)
		return
	case runtime.EventRecoveryFailed, runtime.EventDrained, runtime.EventSubtreeStopped:
	default:
		if d.Message != "" {
			_, _ = fmt.Fprintln(out, d.Message)
		}
		return
	}
	notice(out, e)
}

func hostedActivityLine(out io.Writer, d *wire.Diagnostic) {
	a := d.Activity
	if a == nil {
		return
	}
	view := activityView{Version: 1, Run: d.RunID, ParentRun: d.ParentRunID, Requests: a.Requests, UsagePartial: a.UsagePartial}
	if u := a.Usage; u != nil {
		view.Usage = &activityUsage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
	}
	if op := a.Operation; op != nil {
		view.Operation = &activityOperation{ID: op.OperationID, Tool: op.Name, Action: op.Action, Phase: op.Phase, Outcome: op.Outcome, ElapsedMS: op.ElapsedMS, ShellStatus: op.ShellStatus, ExitCode: op.ExitCode, Command: op.Command, Cwd: op.Cwd, Path: op.Path, Stdout: op.Stdout, Stderr: op.Stderr, Truncated: op.PreviewTruncated}
	}
	if data, err := json.Marshal(view); err == nil {
		_, _ = fmt.Fprintf(out, "activity %s\n", data)
	}
}
