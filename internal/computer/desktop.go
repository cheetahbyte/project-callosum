package computer

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/desktop"
)

func (a *agent) performDesktop(ctx context.Context, op Frame) Frame {
	out := Frame{Type: TypeOutcome, ID: op.ID, Status: StatusFailed, Error: agentErrCapability}
	if a.cfg.Desktop == nil || op.Workspace != desktop.Workspace {
		return out
	}
	var req desktop.Request
	if err := json.Unmarshal(op.Args, &req); err != nil {
		out.Error = "invalid desktop request"
		return out
	}
	res, err := a.cfg.Desktop.Handle(ctx, a.owner, req)
	if err != nil {
		switch {
		case errors.Is(err, desktop.ErrUnknownOutcome):
			out.Status, out.Error = StatusInterrupted, desktop.ErrUnknownOutcome.Error()
		case ctx.Err() != nil:
			out.Status, out.Error = StatusCancelled, agentErrCancelled
		default:
			out.Error = err.Error()
		}
		return out
	}
	data, err := json.Marshal(res)
	if err != nil {
		return out
	}
	return Frame{Type: TypeOutcome, ID: op.ID, Status: StatusOK, Result: data}
}
