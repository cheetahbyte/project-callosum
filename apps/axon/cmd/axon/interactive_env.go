package main

import "github.com/cheetahbyte/axon/internal/tui"

const envHint = "Run on: Local"

// runOnResult is what one Glia call for the Run on picker found. panel is
// the progress picker it replaces, if that is still open.
type runOnResult struct {
	panel *tui.Picker
	items []tui.Item
	id    string
	err   error
}

// localHint is the right-hand prompt hint of a local session that fits room
// cells: the run keys while a run is active, the environment otherwise, and
// the shortcut help for an empty prompt when the environment does not fit.
func (a *attachUI) localHint(room int) string {
	dim := func(s string) string { return tui.StyleDim + s + tui.StyleDimOff }
	switch {
	case a.running && !offers[queueControls](a.client):
	case a.running:
		if h := runHint(room, a.hasQueued()); h != "" {
			return dim(h)
		}
	case len(envHint) <= room:
		return dim(envHint)
	case a.editor.Text() == "" && !a.editor.HasAttachments():
		return dim("? for shortcuts")
	}
	return ""
}
