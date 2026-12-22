package computer

import "context"

func (a *agent) performTransfer(ctx context.Context, op Frame) Frame {
	out := Frame{Type: TypeOutcome, ID: op.ID, Status: StatusFailed}
	receiver := a.receivers[op.Workspace]
	if receiver == nil {
		out.Error = agentErrCapability
		return out
	}
	result, err := receiver.Handle(ctx, a.owner, op.Args)
	switch {
	case err == nil:
		out.Status, out.Result = StatusOK, result
	case ctx.Err() != nil:
		out.Status, out.Error = StatusCancelled, agentErrCancelled
	default:
		out.Error = err.Error()
	}
	return out
}
