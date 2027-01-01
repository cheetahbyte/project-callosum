package runtime

import (
	"context"
	"errors"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

type ComputerHub interface {
	Do(ctx context.Context, req computer.Request, progress func(string)) computer.Outcome
}

type remoteComputer struct {
	hub                 ComputerHub
	computer, workspace string
	desktops            *desktopUse
	attachments         []string
}

var errNotAttached = errors.New("only files attached to this conversation can be copied to the selected computer; nothing was sent")

func (r remoteComputer) attached(source string) (string, error) {
	if !slices.Contains(r.attachments, source) {
		return "", errNotAttached
	}
	return source, nil
}

func attachmentPaths(current []inference.Attachment, prior []inference.Turn) []string {
	var paths []string
	for _, f := range current {
		paths = append(paths, f.Path)
	}
	for _, turn := range prior {
		for _, f := range turn.Attachments {
			paths = append(paths, f.Path)
		}
	}
	return paths
}

var remoteCapabilities = map[string]string{
	"computer_list": computer.CapList, "computer_read": computer.CapRead, "computer_edit": computer.CapEdit,
	"computer_shell": computer.CapShell, "computer_transfer": computer.CapTransfer, "computer_desktop": computer.CapDesktop,
}

type runComputers interface {
	inference.RemoteComputer
	Close()
}

func closeComputers(c runComputers) {
	if c != nil {
		c.Close()
	}
}

func (r remoteComputer) Preselected() bool { return true }

func (r remoteComputer) Close() { r.desktops.Close() }

func (r remoteComputer) Handle(ctx context.Context, call inference.RemoteCall) (inference.RemoteResult, error) {
	req := computer.Request{
		Computer: r.computer, Capability: remoteCapabilities[call.Name], Workspace: r.workspace,
		Args: call.Args, OperationID: call.OperationID,
	}
	switch req.Capability {
	case computer.CapDesktop:
		return r.desktops.desktop(ctx, call.RunID, req)
	case computer.CapTransfer:
		return remoteReport(sendFile(ctx, r.hub, req, r.attached))
	}
	return remoteReport(r.hub.Do(ctx, req, nil))
}

func (rt *Runtime) attachComputers(req Request, withTools bool) (runComputers, error) {
	if req.sessionLocalOnly {
		return nil, nil
	}
	if req.Computer == "" {
		if p := rt.pairedComputers(req.Ephemeral); withTools && p != nil {
			return p, nil
		}
		return nil, nil
	}
	if req.sessionRemoteOnly {
		if p := rt.pairedComputers(false); p != nil {
			return remoteComputer{hub: p.client, computer: req.Computer, workspace: req.ComputerWorkspace, desktops: p.desktopUse}, nil
		}
		return nil, machineInput("the selected Computer owner is unavailable; no work started")
	}
	if rt.opt.Computers == nil {
		return nil, &inference.InputError{Field: "computer", Message: "this runtime has no paired computers; nothing was started or sent"}
	}
	evidenceDir := rt.opt.DataDir
	if req.Ephemeral {
		evidenceDir = ""
	}
	return remoteComputer{hub: rt.opt.Computers, computer: req.Computer, workspace: req.ComputerWorkspace, desktops: newDesktopUse(rt.opt.Computers, evidenceDir)}, nil
}
