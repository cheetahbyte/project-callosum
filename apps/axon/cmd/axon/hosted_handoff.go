package main

import (
	"context"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

const handoffPrompt = "Continue from the handoff summary."

func (a *attachUI) cmdCompact(args string) {
	c, ok := capability[compactControls](a, "/compact")
	if !ok || a.refuseBusy("/compact") {
		return
	}
	a.transfer(func(ctx context.Context) error { return c.Compact(ctx, args) })
}

func (a *attachUI) hostedHandoff(args string) {
	c, ok := capability[handoffControls](a, "/handoff")
	if !ok || a.refuseBusy("/handoff") {
		return
	}
	a.handoff = true
	a.transfer(func(ctx context.Context) error {
		return c.Handoff(ctx, args, func(result terminalapi.HandoffResult, err error) {
			a.sending, a.handoff = false, false
			if err == nil {
				a.switchTo = &hostedSwitch{handoff: &result}
			}
			a.drawAll()
		})
	})
}

func (a *attachUI) transfer(run func(context.Context) error) {
	a.sending = true
	a.doRPC(func(ctx context.Context) (func(), error) {
		err := run(context.WithoutCancel(ctx))
		if err == nil {
			return nil, nil
		}
		return func() {
			a.sending, a.handoff = false, false
			a.notice(tui.StyleError, err.Error())
			a.drawAll()
		}, nil
	})
}

func (a *attachUI) startHandoff(from *attachUI, h *terminalapi.HandoffResult) {
	a.screen.EndStart()
	a.notice(tui.StyleDim, "Handoff from conversation "+h.Source+", which stays saved. /resume opens it again.")
	a.event(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: h.Text}})
	a.endStream()
	a.localNext, from.localNext = from.localNext, nil
	back := from.queueDraft
	from.queueDraft = nil
	if text, images := from.editor.Text(), from.editor.TakeAttachments(); text != "" || len(images) > 0 {
		back = append(back, core.QueuedMessage{Text: text, Display: text, DisplayImages: images})
	}
	if len(back) > 0 {
		a.restoreQueueDraft(back)
	}
	a.sendPrompt(core.QueuedMessage{Text: handoffPrompt, Display: handoffPrompt})
}
