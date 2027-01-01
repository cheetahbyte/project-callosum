package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/tui"
)

// hostedKeys belongs to the attached UI loop; subprocesses deliver results
// back to that loop and never touch UI state themselves.
type hostedKeys struct {
	hostedKeysContext     context.Context
	hostedCancel          context.CancelFunc
	hostedExternalResults chan extEditResult
	hostedRunOnPending    bool
}

func (a *attachUI) startHostedKeys() {
	a.hostedKeysContext, a.hostedCancel = context.WithCancel(context.Background())
}

func (a *attachUI) stopHostedKeys() {
	a.hostedCancel()
	if a.hostedExternalActive() {
		// Reap the child and remove its draft file before exiting.
		<-a.hostedExternalResults
	}
}

func (a *attachUI) hostedExternalActive() bool { return a.hostedExternalResults != nil }

func (a *attachUI) openHostedEditor() {
	line := editorCommand(os.Getenv)
	if line == "" {
		a.notice(tui.StyleWarn, "Set VISUAL or EDITOR to edit the prompt in an editor.")
		return
	}
	path, err := writeHostedDraft(a.editor.Text())
	if err != nil {
		a.notice(tui.StyleError, "Cannot open the editor: "+err.Error())
		return
	}
	cmd := exec.CommandContext(a.hostedKeysContext, "/bin/sh", "-c", line+` "$@"`, line, path) // #nosec G204 -- command is user-supplied; running it is the tool's purpose
	a.runHostedExternal(cmd, path, "")
}

func writeHostedDraft(text string) (string, error) {
	f, err := os.CreateTemp("", "axon-prompt-*.md")
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(text)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

func (a *attachUI) runHostedExternal(cmd *exec.Cmd, path, sandbox string) {
	held, err := a.term.Suspend()
	// Keys already queued from startup precede any newly drained keys.
	a.bootKeys = append(a.bootKeys, held...)
	if err != nil {
		if path != "" {
			_ = os.Remove(path)
		}
		a.notice(tui.StyleError, "Cannot suspend the terminal: "+err.Error())
		return
	}
	cmd.Dir = a.state.Cwd
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	results := make(chan extEditResult, 1)
	a.hostedExternalResults = results
	go func() {
		results <- runHostedExternalCommand(cmd, path, sandbox)
	}()
}

func runHostedExternalCommand(cmd *exec.Cmd, path, sandbox string) extEditResult {
	if path != "" {
		defer func() { _ = os.Remove(path) }()
	}
	r := extEditResult{remote: sandbox, err: cmd.Run()}
	if r.err == nil && path != "" {
		var b []byte
		b, r.err = os.ReadFile(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
		r.text = editedText(b)
	}
	return r
}

func (a *attachUI) finishHostedExternal(r extEditResult) {
	a.hostedExternalResults = nil
	if err := a.term.Resume(); err != nil {
		a.notice(tui.StyleError, "Cannot restore the terminal: "+err.Error())
	}
	if width := a.term.Width(); width != a.width {
		a.width = width
		a.md.SetWidth(a.mdWidth())
		a.screen.DropHistoryPages()
	}
	switch {
	case r.remote != "":
		a.reportResume(true)
		if r.err != nil {
			a.notice(tui.StyleError, fmt.Sprintf("Cannot attach to %s (%v). Try axon attach -- glia rpc --broker %s.", r.remote, r.err, r.remote))
		}
	case r.err != nil:
		a.notice(tui.StyleWarn, fmt.Sprintf("The editor failed (%v); the prompt is unchanged.", r.err))
	case r.text != a.editor.Text():
		a.editor.SetText(r.text)
		a.menu = nil
		a.resetHostedFiles()
	}
	a.screen.Invalidate()
	a.drawAll()
}

// reportHostedResume tells the terminal again how to resume this session,
// after a sandbox client had the terminal.
func (a *attachUI) hostedRunOnIdle() bool {
	if a.running {
		a.notice(tui.StyleWarn, "Wait for the run to finish, or press Esc to abort it.")
		return false
	}
	return true
}

func (a *attachUI) openHostedRunOn(items []tui.Item, pick func(tui.Item)) {
	a.resetHostedFiles()
	a.menu = nil
	a.picker, a.pick = tui.NewPicker("Run on", items), pick
}

func (a *attachUI) loadHostedRunOn(create bool) {
	if !a.hostedRunOnIdle() {
		return
	}
	if a.hostedRunOnPending {
		a.notice(tui.StyleWarn, "Glia is still working.")
		return
	}
	glia, err := exec.LookPath("glia")
	if err != nil {
		a.openHostedRunOn([]tui.Item{{Label: "Local", Mark: true, Detail: "Install Glia to use sandboxes"}}, func(tui.Item) {})
		return
	}
	args := []string{"list", "--json"}
	status := "Loading sandboxes…"
	if create {
		args = []string{"start", "--no-attach", "--json"}
		status = "Creating sandbox… Esc hides progress without stopping Glia."
	}
	a.openHostedRunOn([]tui.Item{{Label: status}}, func(tui.Item) {})
	panel, ctx, dir, results := a.picker, a.hostedKeysContext, a.state.Cwd, a.rpcResults
	a.hostedRunOnPending = true
	go func() {
		cmd := exec.CommandContext(ctx, glia, args...)
		cmd.Dir, cmd.WaitDelay = dir, time.Second
		data, err := cmd.Output()
		r := runOnResult{panel: panel}
		switch {
		case err != nil:
			var exit *exec.ExitError
			if errors.As(err, &exit) && len(exit.Stderr) > 0 {
				err = errors.New(strings.TrimSpace(string(exit.Stderr)))
			}
			r.err = fmt.Errorf("glia %s: %w", args[0], err)
		case create:
			r.id, r.err = newSandboxID(data)
		default:
			r.items, r.err = runOnItems(data)
		}
		select {
		case results <- attachRPCResult{fn: func() { a.finishHostedRunOn(r); a.drawAll() }}:
		case <-ctx.Done():
		}
	}()
}

func (a *attachUI) finishHostedRunOn(r runOnResult) {
	a.hostedRunOnPending = false
	active := a.picker == r.panel
	if active {
		a.picker, a.pick = nil, nil
	}
	switch {
	case r.err != nil:
		a.notice(tui.StyleError, r.err.Error())
	case !active:
		if r.id != "" {
			a.notice(tui.StyleDim, "Sandbox "+r.id+" is ready. Press Ctrl+E to attach.")
		}
	case r.id != "":
		a.attachHostedSandbox(r.id)
	default:
		a.openHostedRunOn(r.items, a.chooseHostedRunOn)
	}
}

func (a *attachUI) chooseHostedRunOn(item tui.Item) {
	switch item.Value {
	case "":
	case ":new":
		a.picker = tui.NewPicker("Create sandbox?", []tui.Item{
			{Label: "Cancel"},
			{Label: "Upload repository and start sandbox", Value: ":new", Detail: "Includes local changes and untracked files. Charges may apply."},
		})
		a.pick = func(it tui.Item) {
			if it.Value == ":new" {
				a.loadHostedRunOn(true)
			}
		}
	default:
		a.attachHostedSandbox(item.Value)
	}
}

func (a *attachUI) attachHostedSandbox(id string) {
	if !a.hostedRunOnIdle() {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		a.notice(tui.StyleError, "Cannot find the Axon executable: "+err.Error())
		return
	}
	a.runHostedExternal(exec.CommandContext(a.hostedKeysContext, exe, "attach", "--label", id, "--", "glia", "rpc", "--broker", id), "", id) // #nosec G204 -- re-executes current axon binary to attach to glia broker
}

// The attached UI already loads image paths and reads the clipboard off-loop.
// Local users also get feedback while reading and clear old media hints on edit.
func (a *attachUI) updateHostedMediaHint(k tui.Key) {
	if k.Name == "ctrl+v" && !k.Alt {
		if !a.clipBusy {
			a.attachHint = "Reading the clipboard…"
		}
	} else {
		a.attachHint = ""
	}
}
