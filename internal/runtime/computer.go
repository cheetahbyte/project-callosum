package runtime

import (
	"context"
	"encoding/json"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// ComputerHub performs operations on paired Computers. *computer.Hub
// implements it: it settles every operation exactly once, never replays one
// and never substitutes another Computer.
type ComputerHub interface {
	Do(ctx context.Context, req computer.Request, progress func(string)) computer.Outcome
}

// remoteComputer is the one Computer and Workspace a request selected. It
// has no way to name another.
type remoteComputer struct {
	hub                 ComputerHub
	computer, workspace string
}

var remoteCapabilities = map[string]string{
	"computer_list": computer.CapList, "computer_read": computer.CapRead, "computer_edit": computer.CapEdit,
}

// Handle dispatches one operation under the run's operation ID and reports
// the hub's outcome as JSON: status, operation_id, computer, workspace and
// the result or error.
func (r remoteComputer) Handle(ctx context.Context, call inference.RemoteCall) (string, error) {
	out := r.hub.Do(ctx, computer.Request{
		Computer: r.computer, Capability: remoteCapabilities[call.Name], Workspace: r.workspace,
		Args: call.Args, OperationID: call.OperationID,
	}, nil)
	b, err := json.Marshal(out)
	return string(b), err
}

// attachComputer validates the computer a request selected. It returns nil
// when none was selected.
func (rt *Runtime) attachComputer(req Request) (inference.RemoteComputer, error) {
	if req.Computer == "" {
		return nil, nil
	}
	if rt.opt.Computers == nil {
		return nil, &inference.InputError{Field: "computer", Message: "this runtime has no paired computers; nothing was started or sent"}
	}
	return remoteComputer{hub: rt.opt.Computers, computer: req.Computer, workspace: req.ComputerWorkspace}, nil
}
