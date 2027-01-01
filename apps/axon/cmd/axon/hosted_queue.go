package main

import (
	"context"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

const queueDraftNotice = "Queued drafts are waiting. Make room for their images, then press Alt+Up to restore them."

func (a *attachUI) submitHostedQueue(q core.QueuedMessage) {
	if a.queueBusy {
		a.restoreQueueDraft([]core.QueuedMessage{q})
		a.notice(tui.StyleDim, "Wait for the previous queue action, then retry.")
		return
	}
	queue, ok := capability[steerControls](a, "Sending while a reply is running")
	if !ok {
		a.restoreQueueDraft([]core.QueuedMessage{q})
		return
	}
	a.queueBusy = true
	op := a.opID
	done := func(id int64, err error) {
		a.queueBusy = false
		if err != nil {
			a.restoreQueueDraft([]core.QueuedMessage{q})
			a.notice(tui.StyleError, err.Error())
		} else {
			q.RequestID = id
			a.queued = append(a.queued, q)
		}
		a.drawAll()
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		if err := queue.QueueInput(ctx, op, q, done); err != nil {
			return func() { done(0, err) }, nil
		}
		return nil, nil
	})
}

// restoreQueueDraft keeps whole messages when a recovery would overflow the
// editor's attachment limit. Alt+Up can retrieve the remainder even when idle.
func (a *attachUI) restoreQueueDraft(back []core.QueuedMessage) {
	a.queueDraft = append(a.queueDraft, back...)
	if len(a.queueDraft) == 0 {
		return
	}
	n, count := 0, len(a.editor.Attachments())
	for _, q := range a.queueDraft {
		count += len(q.DisplayImages)
		if count > attach.MaxCount {
			break
		}
		n++
	}
	if n > 0 {
		a.menu = nil
		restoreQueuedInput(a.editor, a.queueDraft[:n])
		clear(a.queueDraft[:n])
		a.queueDraft = a.queueDraft[n:]
	}
	if len(a.queueDraft) != 0 {
		a.notice(tui.StyleDim, queueDraftNotice)
	}
}

func (a *attachUI) editHostedQueue() bool {
	if len(a.queueDraft)+len(a.localNext) != 0 {
		back := a.localNext
		a.localNext = nil
		a.restoreQueueDraft(back)
		a.drawAll()
		return true
	}
	if a.opID == "" || len(a.queued) == 0 {
		return false
	}
	if a.target.callosum {
		a.notice(tui.StyleDim, "Corrections already sent to Callosum cannot be taken back.")
		a.drawAll()
		return true
	}
	if a.queueBusy {
		return true
	}
	count := len(a.editor.Attachments())
	for _, q := range a.queued {
		count += len(q.DisplayImages)
	}
	if count > attach.MaxCount {
		a.notice(tui.StyleDim, "Taking back the queue would exceed eight images. Remove attachments from this draft or let queued messages send first.")
		a.drawAll()
		return true
	}
	queue, ok := capability[queueControls](a, "Editing the queue")
	if !ok {
		a.drawAll()
		return true
	}
	a.queueBusy = true
	op := a.opID
	done := func(ids []int64, texts []string, err error) {
		a.queueBusy = false
		if err != nil {
			a.notice(tui.StyleError, err.Error())
		} else {
			a.restoreTakenQueue(ids, texts)
		}
		a.drawAll()
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		if err := queue.TakeQueuedInOrder(ctx, op, done); err != nil {
			return func() { done(nil, nil, err) }, nil
		}
		return nil, nil
	})
	return true
}

func (a *attachUI) restoreTakenQueue(ids []int64, texts []string) {
	back := make([]core.QueuedMessage, len(texts))
	for i, text := range texts {
		back[i].Display = text
	}
	// Image-bearing queues can only be taken by their own submitter. For
	// text-only queues, IDs can omit other clients' messages.
	if len(ids) == len(texts) {
		for i, id := range ids {
			for _, q := range a.queued {
				if q.RequestID == id {
					back[i] = q
					break
				}
			}
		}
	}
	for _, id := range ids {
		a.queued = removeQueued(a.queued, id)
	}
	a.restoreQueueDraft(back)
}
