package hosted

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func diagnostic(ev runtime.Event) *wire.Diagnostic {
	d := &wire.Diagnostic{Kind: string(ev.Kind), RunID: ev.RunID, ParentRunID: ev.ParentRunID}
	switch ev.Kind {
	case runtime.EventProgress:
		return progressDiagnostic(d, ev.Progress)
	case runtime.EventSettings:
		v := ev.Settings
		d.Settings = &wire.RunSettings{EndpointSource: endpointSource(v.Endpoint.Source), Upstream: diagnosticSetting(v.Upstream), Model: diagnosticSetting(v.Model), Effort: diagnosticSetting(v.Effort)}
	case runtime.EventSkill:
		v := ev.Skill
		d.Skill = &wire.ActiveSkill{Name: v.Name, Source: v.Source, Path: v.Path, Bytes: v.Bytes, SHA256: v.SHA256}
	case runtime.EventGuidance:
		g := ev.Guidance
		d.Path, d.Loaded, d.Bytes, d.SHA256, d.Reason = g.Path, g.Loaded, g.Bytes, g.SHA256, g.Skipped
	case runtime.EventRecovered:
		r := ev.Recovery
		d.RunID, d.ConversationID, d.Outcome = r.RunID, r.ConversationID, r.Disposition
		d.Confirmed, d.Unknown, d.NotStarted = r.Confirmed, r.Unknown, r.NotStarted
	case runtime.EventRecoveryFailed:
		d.Reason = ev.Reason
	case runtime.EventChildAccepted, runtime.EventChildSettled, runtime.EventChildUnfinished:
		c := ev.Child
		d.Depth, d.Outcome, d.Requests = c.Depth, c.Outcome, c.Requests
		d.AllowDelegation, d.ParentTerminal = c.AllowDelegation, c.ParentTerminal
	case runtime.EventUnknownEffect, runtime.EventUnconfirmed:
		o := ev.Operation
		d.RunID, d.OperationID, d.Tool = o.RunID, o.OperationID, o.Tool
	case runtime.EventDraining:
		d.Outstanding = ev.Outstanding
		if ev.Result != nil {
			d.Result = convertResult(*ev.Result)
		}
	case runtime.EventDrained, runtime.EventSubtreeStopped:
		d.Outstanding, d.Stopped, d.Interrupted = ev.Outstanding, ev.Stopped, ev.Interrupted
	case runtime.EventMCPAttached:
		d.Name, d.SHA256 = ev.MCP.Name, ev.MCP.SHA256
	case runtime.EventMCPUnavailable:
		d.Name, d.Reason = ev.MCP.Name, ev.Reason
	default:
		return nil
	}
	return d
}

func endpointSource(s config.Source) string {
	switch s {
	case config.SourceRequest, config.SourceConnection, config.SourceEnv, config.SourceProject, config.SourceUser, config.SourceAccount, config.SourceDefault, config.SourceConversation:
		return string(s)
	default:
		return ""
	}
}

func diagnosticSetting(s runtime.Setting) wire.Setting {
	return wire.Setting{Value: s.Value, Source: string(s.Source)}
}

func progressDiagnostic(d *wire.Diagnostic, e inference.Event) *wire.Diagnostic {
	if e.Kind == inference.EventDelegation {
		info := e.Delegation
		d.Delegation = &wire.DelegationProgress{Phase: string(info.Phase), ChildRunID: info.ChildRunID, RequestID: info.RequestID, Superseded: info.Superseded, Outstanding: info.Outstanding}
		return d
	}
	if d.ParentRunID != "" {
		if e.Kind == inference.EventStarted {
			d.ChildRequest = e.Run.RequestID
			d.RunID = e.Run.RunID
			return d
		}
		if e.Kind == inference.EventTool {
			d.ChildTool = convertTool(e.Tool)
			return d
		}
		return nil
	}
	d.Kind = string(e.Kind)
	switch e.Kind {
	case inference.EventContext:
		c := e.Context
		d.Context = &wire.ContextMask{RequestID: c.RequestID, Masked: c.Masked, MaskedBytes: c.MaskedBytes, ContextBytes: c.ContextBytes, Limit: c.Limit}
	case inference.EventActivity:
		if e.Activity == nil {
			return nil
		}
		a := e.Activity
		d.Activity = &wire.RunActivity{Requests: a.Requests, UsagePartial: a.UsagePartial, Usage: convertUsage(a.Usage)}
		if op := a.Operation; op != nil {
			d.Activity.Operation = &wire.OperationActivity{Tool: *convertTool(op.ToolInfo), Action: op.Action, Command: op.Command, Cwd: op.Cwd,
				Path: op.Path, Stdout: op.Stdout, Stderr: op.Stderr, PreviewTruncated: op.PreviewTruncated}
			d.Activity.Operation.Arguments = string(op.Arguments)
			if op.Result != nil {
				d.Activity.Operation.Result = &wire.ToolResult{Content: op.Result.Content, IsError: op.Result.IsError}
			}
			d.Activity.Operation.MCPStatus, d.Activity.Operation.MCPTool = op.MCPStatus, op.MCPTool
		}
	default:
		return nil
	}
	return d
}

// Snapshot copies can have private fields cleared without modifying the log.
func publicSnapshot(s wire.Snapshot) wire.Snapshot {
	s.Diagnostics = nil
	s.OwnerWorkspace = ""
	s.HandoffOf, s.RecordBytes, s.SwitchedFrom, s.FollowsRunID = "", 0, "", ""
	return s
}

func (r *run) snapshotFor(ctx context.Context) wire.Snapshot {
	s := r.snapshot()
	if _, paired := remote.PrincipalFrom(ctx); paired {
		return publicSnapshot(s)
	}
	return s
}

func publicFrames(frames []wire.Frame) {
	for i := range frames {
		f := &frames[i]
		if f.Snapshot != nil {
			snap := publicSnapshot(*f.Snapshot)
			f.Snapshot = &snap
		}
		if f.Event != nil {
			f.Event = publicEvent(f.Event)
		}
	}
}

func publicEvent(e *wire.Event) *wire.Event {
	if e.Kind == wire.EventDiagnostic || e.Kind == wire.EventReasoning {
		return &wire.Event{Kind: wire.EventText}
	}
	if e.Tool == nil || e.Tool.MCPStatus == "" && e.Tool.MCPTool == "" {
		return e
	}
	ev, tool := *e, *e.Tool
	tool.MCPStatus, tool.MCPTool = "", ""
	ev.Tool = &tool
	return &ev
}

func (r *run) note(d *wire.Diagnostic) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return
	}
	if !r.started {
		r.pendingDiagnostics = append(r.pendingDiagnostics, d)
		if len(r.pendingDiagnostics) > 64 {
			r.pendingDiagnostics = r.pendingDiagnostics[1:]
		}
		return
	}
	r.log.append(wire.Event{Kind: wire.EventDiagnostic, Diagnostic: d})
	r.notifyLocked()
}

func withoutDetail(d wire.Diagnostic) wire.Diagnostic {
	if d.Activity == nil || d.Activity.Operation == nil {
		return d
	}
	a, op := *d.Activity, *d.Activity.Operation
	op.Arguments, op.Result = "", nil
	a.Operation = &op
	d.Activity = &a
	return d
}

func eventBytes(e wire.Event) int {
	if d := e.Diagnostic; d != nil && d.Activity != nil && d.Activity.Operation != nil {
		op := d.Activity.Operation
		size := len(op.Arguments)
		if op.Result != nil {
			size += len(op.Result.Content)
		}
		return size + len(op.Command) + len(op.Cwd) + len(op.Path) + len(op.Stdout) + len(op.Stderr)
	}
	return len(e.Text)
}
