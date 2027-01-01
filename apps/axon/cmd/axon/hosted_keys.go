package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"

	"github.com/cheetahbyte/axon/internal/tui"
)

// hostedKeys belongs to the attached UI loop; subprocesses deliver results
// back to that loop and never touch UI state themselves.
type hostedKeys struct {
	hostedKeysContext     context.Context
	hostedCancel          context.CancelFunc
	hostedExternalResults chan extEditResult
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
	a.runHostedExternal(cmd, path)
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

func (a *attachUI) runHostedExternal(cmd *exec.Cmd, path string) {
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
		results <- runHostedExternalCommand(cmd, path)
	}()
}

func runHostedExternalCommand(cmd *exec.Cmd, path string) extEditResult {
	if path != "" {
		defer func() { _ = os.Remove(path) }()
	}
	r := extEditResult{err: cmd.Run()}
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
