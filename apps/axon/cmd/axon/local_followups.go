package main

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

// A Callosum host queues no follow-ups, so the terminal keeps them in
// localNext and sends the next one as a prompt when a run succeeds.

// holdCallosumInput takes input submitted while a run starts or is active,
// unless it can go to the host as steering.
func (a *attachUI) holdCallosumInput(q core.QueuedMessage) bool {
	switch {
	case q.FollowUp, a.compacting, a.handoff && a.running:
		a.localNext = append(a.localNext, q)
	case a.opID == "":
		a.restoreQueueDraft([]core.QueuedMessage{q})
		a.notice(tui.StyleDim, "The run is still starting. Press Enter again once it has, or Alt+Enter to send this after it.")
	default:
		return false
	}
	return true
}

// promptCallosum starts a run with q. Text that does not start one returns
// to the input.
func (a *attachUI) promptCallosum(q core.QueuedMessage) {
	a.sending = true
	a.doRPC(func(ctx context.Context) (func(), error) {
		err := a.client.Prompt(ctx, q.Text, q.DisplayImages)
		if err == nil {
			return nil, nil
		}
		return func() {
			a.sending = false
			a.restoreQueueDraft([]core.QueuedMessage{q})
			a.notice(tui.StyleError, err.Error())
			a.drawAll()
		}, nil
	})
}

// settleFollowUps sends the next follow-up after a run that succeeded, and
// otherwise returns back and every follow-up to the input.
func (a *attachUI) settleFollowUps(succeeded bool, back []core.QueuedMessage) {
	if succeeded && len(back) == 0 && len(a.localNext) > 0 {
		q := a.localNext[0]
		a.localNext = slices.Delete(a.localNext, 0, 1)
		a.sendPrompt(q)
		return
	}
	if !succeeded || len(back) > 0 {
		back = append(back, a.localNext...)
		a.localNext = nil
	}
	if len(back) > 0 {
		a.restoreQueueDraft(back)
	}
}

// confirmUnsent reports whether the terminal may leave. The first request
// with follow-ups waiting only warns.
func (a *attachUI) confirmUnsent() bool {
	if len(a.localNext) == 0 || a.unsentArmed {
		return true
	}
	a.unsentArmed = true
	a.notice(tui.StyleWarn, fmt.Sprintf("Leaving drops %s kept only in this terminal. Leave again to confirm, or press Alt+Up to take the text back.",
		plural(len(a.localNext), "unsent follow-up", "unsent follow-ups")))
	return false
}

// printUnsent writes the follow-ups that the terminal left with, whatever
// made it leave.
func (a *attachUI) printUnsent(w io.Writer) {
	if len(a.localNext) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "axon: %s not sent:\n", plural(len(a.localNext), "follow-up was", "follow-ups were"))
	for _, q := range a.localNext {
		_, _ = fmt.Fprintf(w, "\n%s\n", tui.Sanitize(q.Text))
	}
}

// waitingRows shows the messages waiting in the host, then those waiting here.
func (a *attachUI) waitingRows(width int) []string {
	rows := queueRows(a.queued, width, maxQueueRows)
	return append(rows, labelledRows(a.localNext, width, max(2, maxQueueRows-len(rows)), func(core.QueuedMessage) string {
		return "Next turn, only in this terminal  "
	})...)
}
