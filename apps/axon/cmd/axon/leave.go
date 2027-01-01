package main

import "github.com/cheetahbyte/axon/internal/tui"

func (a *attachUI) refuseBusy(action string) bool {
	if !a.running && !a.sending {
		return false
	}
	a.notice(tui.StyleDim, "Wait for the current run to finish before "+action+".")
	return true
}

func (a *attachUI) requestQuit() {
	if a.confirmUnsent() {
		a.userQuit, a.quitting = true, true
	}
}

func (a *attachUI) cmdDetach(string) {
	a.quitting = a.confirmUnsent()
}
