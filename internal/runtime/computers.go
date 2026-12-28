package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/transfer"
)

const (
	// computersDir holds the Computer hub's state below the data directory.
	computersDir = "computers"
	// releaseWait bounds how long an ending run waits to give up a desktop.
	releaseWait  = 5 * time.Second
	releaseRetry = 100 * time.Millisecond
)

// pairedComputers gives one run every Computer paired with this runtime.
// Each call names its Computer; nothing is retried or redirected.
type pairedComputers struct {
	client    *control.Client
	workspace string // resolves the relative source of a transfer
	*desktopUse
}

// desktopUse performs the desktop actions of one run, keeps their
// screenshots and gives up every desktop the run may hold on Close.
type desktopUse struct {
	hub ComputerHub
	// evidenceDir is the data directory screenshots are saved below, or
	// empty for an ephemeral run.
	evidenceDir string

	mu       sync.Mutex
	desktops map[string]string // Computers whose desktop this run may hold, to its run ID
}

// pairedComputers returns the paired Computers of a new run, or nil when no
// hub has a control socket in the data directory.
func (rt *Runtime) pairedComputers(ephemeral bool) *pairedComputers {
	if !filepath.IsAbs(rt.opt.DataDir) {
		return nil
	}
	socket := filepath.Join(rt.opt.DataDir, computersDir, control.SocketName)
	if info, err := os.Stat(socket); err != nil || info.Mode().Type() != os.ModeSocket {
		return nil
	}
	evidenceDir := rt.opt.DataDir
	if ephemeral {
		evidenceDir = ""
	}
	client := control.NewClient(socket)
	return &pairedComputers{client: client, workspace: rt.opt.Workspace, desktopUse: newDesktopUse(client, evidenceDir)}
}

func newDesktopUse(hub ComputerHub, evidenceDir string) *desktopUse {
	return &desktopUse{hub: hub, evidenceDir: evidenceDir, desktops: map[string]string{}}
}

// Preselected is false: each call names its target.
func (p *pairedComputers) Preselected() bool { return false }

// Handle performs one call on the Computer it names.
func (p *pairedComputers) Handle(ctx context.Context, call inference.RemoteCall) (inference.RemoteResult, error) {
	if call.Name == "computer_discover" {
		return remoteReport(p.discover(ctx, call.OperationID))
	}
	// Everything but the target goes to the Computer unchanged.
	var args map[string]json.RawMessage
	if err := json.Unmarshal(call.Args, &args); err != nil {
		return inference.RemoteResult{}, err
	}
	var target struct{ Computer, Workspace string }
	if err := json.Unmarshal(call.Args, &target); err != nil {
		return inference.RemoteResult{}, err
	}
	delete(args, "computer")
	delete(args, "workspace")
	raw, err := json.Marshal(args)
	if err != nil {
		return inference.RemoteResult{}, err
	}
	req := computer.Request{Computer: target.Computer, Workspace: target.Workspace, Capability: remoteCapabilities[call.Name], OperationID: call.OperationID, Args: raw}
	switch req.Capability {
	case computer.CapDesktop:
		return p.desktop(ctx, call.RunID, req)
	case computer.CapTransfer:
		return remoteReport(sendFile(ctx, p.client, req, func(source string) (string, error) {
			if !filepath.IsAbs(source) {
				source = filepath.Join(p.workspace, source)
			}
			return source, nil
		}))
	}
	return remoteReport(p.client.Do(ctx, req, nil))
}

func remoteReport(out computer.Outcome) (inference.RemoteResult, error) {
	b, err := json.Marshal(out)
	return inference.RemoteResult{Report: string(b)}, err
}

// discover lists the paired Computers with the tools each Workspace
// supports now.
func (p *pairedComputers) discover(ctx context.Context, id string) computer.Outcome {
	type workspace struct {
		Name  string   `json:"workspace"`
		Tools []string `json:"tools"`
	}
	type entry struct {
		ID         string      `json:"id"`
		Name       string      `json:"name"`
		Connected  bool        `json:"connected"`
		Workspaces []workspace `json:"workspaces"`
	}
	out := computer.Outcome{OperationID: id, Status: computer.StatusDisconnected, Error: "the Computer hub is unavailable; no computer was contacted"}
	found, err := p.client.Computers(ctx)
	if err != nil {
		return out
	}
	tools := map[string]string{}
	for tool, capability := range remoteCapabilities {
		tools[capability] = tool
	}
	list := make([]entry, 0, len(found))
	for _, c := range found {
		e := entry{ID: c.ID, Name: c.Name, Connected: c.Connected, Workspaces: []workspace{}}
		at := map[string]int{}
		for _, capability := range c.Capabilities {
			tool, known := tools[capability.Name]
			if !known {
				continue
			}
			i, seen := at[capability.Workspace]
			if !seen {
				i = len(e.Workspaces)
				at[capability.Workspace] = i
				e.Workspaces = append(e.Workspaces, workspace{Name: capability.Workspace})
			}
			e.Workspaces[i].Tools = append(e.Workspaces[i].Tools, tool)
		}
		list = append(list, e)
	}
	if out.Result, err = json.Marshal(map[string]any{"computers": list}); err == nil {
		out.Status, out.Error = computer.StatusOK, ""
	}
	return out
}

// sendFile sends the local file or directory that resolve permits. Its
// requests are separate operations whose IDs start with the run's operation
// ID. The first one that does not succeed decides how the transfer settled.
func sendFile(ctx context.Context, hub ComputerHub, req computer.Request, resolve func(string) (string, error)) computer.Outcome {
	out := computer.Outcome{OperationID: req.OperationID, Computer: req.Computer, Capability: req.Capability, Workspace: req.Workspace, Status: computer.StatusOK}
	var a struct{ Source, Destination string }
	if err := json.Unmarshal(req.Args, &a); err != nil {
		out.Status, out.Error = computer.StatusFailed, "invalid transfer arguments"
		return out
	}
	source, err := resolve(a.Source)
	if err != nil {
		out.Status, out.Error = computer.StatusFailed, err.Error()
		return out
	}
	n := 0
	err = transfer.Send(ctx, source, a.Destination, func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
		n++
		step := req
		step.OperationID, step.Args = req.OperationID+"-"+strconv.Itoa(n), raw
		got := hub.Do(ctx, step, nil)
		if got.Status == computer.StatusOK {
			return got.Result, nil
		}
		if out.Status == computer.StatusOK {
			out.Status = got.Status
		}
		return nil, errors.New(got.Error)
	})
	switch {
	case err == nil:
		out.Status = computer.StatusOK
		out.Result, _ = json.Marshal(map[string]string{"destination": a.Destination})
		return out
	case out.Status != computer.StatusOK:
	case ctx.Err() != nil:
		out.Status = computer.StatusCancelled
	default:
		out.Status = computer.StatusFailed
	}
	out.Error = err.Error()
	return out
}

// desktop performs one desktop action as run runID and takes the screenshot
// out of the report.
func (d *desktopUse) desktop(ctx context.Context, runID string, req computer.Request) (inference.RemoteResult, error) {
	var action desktop.Request
	if err := json.Unmarshal(req.Args, &action); err != nil {
		return inference.RemoteResult{}, err
	}
	action.Run = runID
	out := d.act(ctx, req, action)
	if out.Status != computer.StatusOK {
		return remoteReport(out)
	}
	var res desktop.Response
	if json.Unmarshal(out.Result, &res) != nil {
		out.Status, out.Result, out.Error = computer.StatusInterrupted, nil, "the computer did not report the result correctly; the action may have taken effect"
		return remoteReport(out)
	}
	shot := validScreenshot(res.PNG)
	if action.Action == "screenshot" && !shot {
		out.Status, out.Result, out.Error = computer.StatusFailed, nil, "the computer returned no usable screenshot"
		return remoteReport(out)
	}
	view := struct {
		Text       string `json:"text,omitempty"`
		Screenshot string `json:"screenshot,omitempty"`
	}{Text: res.Text}
	if shot {
		view.Screenshot = "shown to you as an image"
		if d.evidenceDir != "" && desktop.SaveEvidence(d.evidenceDir, runID, req.OperationID, res.PNG) != nil {
			view.Screenshot += "; it could not be saved for the user"
		}
	}
	var err error
	if out.Result, err = json.Marshal(view); err != nil {
		return inference.RemoteResult{}, err
	}
	report, err := remoteReport(out)
	if shot {
		report.PNG = res.PNG
	}
	return report, err
}

// act sends one desktop request and notes whether the run may now hold that
// desktop.
func (d *desktopUse) act(ctx context.Context, req computer.Request, action desktop.Request) computer.Outcome {
	req.Workspace = desktop.Workspace
	var err error
	if req.Args, err = json.Marshal(action); err != nil {
		return computer.Outcome{OperationID: req.OperationID, Status: computer.StatusFailed, Error: "invalid desktop arguments"}
	}
	out := d.hub.Do(ctx, req, nil)
	if out.Status != computer.StatusDenied && out.Status != computer.StatusDisconnected && !desktopBusy(out) {
		d.mu.Lock()
		d.desktops[req.Computer] = action.Run
		d.mu.Unlock()
	}
	return out
}

func desktopBusy(out computer.Outcome) bool {
	return out.Status == computer.StatusFailed && strings.Contains(out.Error, desktop.ErrBusy.Error())
}

// validScreenshot reports whether data is a bounded PNG a model can be sent.
func validScreenshot(data []byte) bool {
	if len(data) > desktop.MaxScreenshot {
		return false
	}
	_, err := png.DecodeConfig(bytes.NewReader(data))
	return err == nil
}

// Close gives up every desktop the run may hold, also after the run was
// cancelled. A Computer that cannot be reached releases it by itself.
func (d *desktopUse) Close() {
	d.mu.Lock()
	held := d.desktops
	d.desktops = map[string]string{}
	d.mu.Unlock()
	if len(held) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), releaseWait)
	defer cancel()
	var wg sync.WaitGroup
	for id, runID := range held {
		wg.Go(func() { d.release(ctx, id, runID) })
	}
	wg.Wait()
}

// release repeats only while the desktop is busy: a cancelled action of this
// run may still be stopping. A busy refusal did nothing.
func (d *desktopUse) release(ctx context.Context, id, runID string) {
	args, err := json.Marshal(desktop.Request{Action: "release", Run: runID})
	if err != nil {
		return
	}
	for {
		out := d.hub.Do(ctx, computer.Request{
			Computer: id, Workspace: desktop.Workspace, Capability: computer.CapDesktop, OperationID: computer.NewID("release_"), Args: args,
		}, nil)
		if !desktopBusy(out) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(releaseRetry):
		}
	}
}
