package hosted

import (
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

func convertEvent(ev inference.Event) (wire.Event, bool) {
	switch ev.Kind {
	case inference.EventStarted:
		return wire.Event{Kind: wire.EventStarted}, true
	case inference.EventState:
		return wire.Event{Kind: wire.EventState, State: string(ev.State)}, true
	case inference.EventText:
		return wire.Event{Kind: wire.EventText, Text: ev.Text}, true
	case inference.EventReasoning:
		return wire.Event{Kind: wire.EventReasoning, Text: ev.Text}, true
	case inference.EventRequest:
		return wire.Event{Kind: wire.EventRequest, Request: &wire.Request{
			RequestID: ev.Request.RequestID,
			Number:    ev.Request.Number,
		}}, true
	case inference.EventTool:
		return wire.Event{Kind: wire.EventTool, Tool: convertTool(ev.Tool)}, true
	case inference.EventSteering:
		return wire.Event{Kind: wire.EventSteering, Steering: &wire.Steering{
			Phase:     string(ev.Steering.Phase),
			ID:        ev.Steering.ID,
			RequestID: ev.Steering.RequestID,
			Position:  ev.Steering.Position,
			Tool:      ev.Steering.Tool,

			Notification: ev.Steering.Notification,
		}}, true
	default:
		return wire.Event{}, false
	}
}

func convertTool(t inference.ToolInfo) *wire.Tool {
	out := &wire.Tool{
		OperationID: t.OperationID,
		ParentID:    t.ParentID,
		RequestID:   t.RequestID,
		Name:        t.Name,
		Phase:       string(t.Phase),
		Outcome:     string(t.Outcome),
		Truncated:   t.Truncated,
		ElapsedMS:   t.Elapsed.Milliseconds(),
		ChangedPath: t.ChangedPath,
		ShellStatus: t.ShellStatus,
	}
	if t.ExitCode != nil {
		code := *t.ExitCode
		out.ExitCode = &code
	}
	return out
}

func convertResult(res inference.Result) *wire.Result {
	out := &wire.Result{
		Outcome:         string(res.Outcome),
		Partial:         res.Partial,
		FinishReason:    res.FinishReason,
		UpstreamOutcome: string(res.Upstream),
		ElapsedMS:       res.Elapsed.Milliseconds(),
		CommentaryEnds:  res.CommentaryEnds,
		UsagePartial:    res.UsagePartial,
		Requests:        res.Requests,
		ToolCalls:       res.ToolCalls,
	}
	out.Usage = convertUsage(res.Usage)
	if f := res.Failure; f != nil {
		out.Failure = &wire.Failure{Category: string(f.Category), Status: f.Status, Message: f.Message}
	}
	return out
}

func convertUsage(u *inference.Usage) *wire.Usage {
	if u == nil {
		return nil
	}
	return &wire.Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Cost: u.Cost}
}
