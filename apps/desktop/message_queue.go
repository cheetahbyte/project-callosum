package main

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type queueRow struct {
	id, text, reason string
	held, release    bool
}

type messageQueue struct {
	rows             *ui.Signal[[]queueRow]
	editing, draft   *ui.Signal[string]
	pending          *runtime.EnqueueRequest
	writing, reading bool
	revision         int
}

func newMessageQueue() messageQueue {
	return messageQueue{rows: ui.NewSignalFunc[[]queueRow](nil, slices.Equal), editing: ui.NewSignal(""), draft: ui.NewSignal("")}
}

func (a *app) optionEnter(c *chat) {
	t := c.live.Peek()
	draft := c.draft.Peek()
	command, _ := cutSubmissionWord(strings.TrimSpace(draft))
	if c.side != nil || command == "/side" || t == nil && (c.queue.pending == nil || c.queue.pending.Message != strings.TrimSpace(draft)) {
		a.submit(c)
		return
	}
	text, _, skill := parseSkillSubmission(draft)
	switch {
	case c.host != "" || c.assistant != "" || c.workRun != "":
		c.problem.Set("Queue messages in a local project chat.")
	case len(c.files.Peek()) != 0 || skill:
		c.problem.Set("Queue plain text without skills or attachments.")
	case text == "":
		return
	default:
		req := runtime.EnqueueRequest{ConversationID: c.id.Peek(), Message: text, RequestID: rand.Text()}
		if last := c.queue.pending; last != nil && last.Message == text && (t == nil || t.runID == last.AfterRunID) {
			req = *last
		} else if t != nil && t.runID != "" {
			req.AfterRunID = t.runID
		} else {
			c.problem.Set("Wait for the runtime to accept this turn first.")
			return
		}
		l := a.link(c)
		a.changeQueue(c, func(ctx context.Context, rt *runtime.Runtime) (runtime.QueuedMessage, error) {
			if err := a.ensureQueueHost(l); err != nil {
				return runtime.QueuedMessage{}, err
			}
			return rt.EnqueueMessage(ctx, req)
		}, func(err error) {
			if err != nil {
				c.queue.pending = &req
				return
			}
			c.queue.pending = nil
			if c.draft.Peek() == draft {
				c.draft.Set("")
			}
		})
	}
}

func (a *app) ensureQueueHost(l link) error {
	host, _, err := a.ready(l)
	if err == nil {
		host.CloseIdleConnections()
	}
	return err
}

type queueChange func(context.Context, *runtime.Runtime) (runtime.QueuedMessage, error)

func (a *app) changeQueue(c *chat, change queueChange, done func(error)) {
	q := &c.queue
	if q.writing {
		return
	}
	q.writing = true
	q.revision++
	c.problem.Set("")
	l := a.link(c)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
		defer cancel()
		var item runtime.QueuedMessage
		err := a.sameCheckout(l)
		if err == nil {
			item, err = change(ctx, a.back.runtime(l.workspace))
		}
		a.ui.Post(func() {
			q.writing = false
			if done != nil {
				done(err)
			}
			switch {
			case errors.Is(err, runtime.ErrQueuedMessageStarted):
				c.goal = item.RunID
			case err != nil:
				c.problem.Set("Could not change the queue: " + err.Error())
			}
			a.refreshQueue(c)
		})
	}()
}

func (a *app) refreshQueue(c *chat) {
	q := &c.queue
	id := c.id.Peek()
	if id == "" || c.side != nil || c.host != "" || c.assistant != "" || c.workRun != "" || q.writing {
		return
	}
	q.revision++
	if q.reading {
		return
	}
	q.reading = true
	rev, rt := q.revision, a.back.runtime(c.workspace)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, readTimeout)
		defer cancel()
		view, err := rt.ReadQueue(ctx, id)
		a.ui.Post(func() {
			q.reading = false
			if q.revision != rev {
				a.refreshQueue(c)
				return
			}
			if err != nil {
				if len(q.rows.Peek()) > 0 {
					c.problem.Set("Could not refresh the queue: " + err.Error())
				}
				return
			}
			a.showQueue(c, view)
		})
	}()
}

func (a *app) showQueue(c *chat, v runtime.QueueView) {
	var rows []queueRow
	var latest string
	for _, m := range v.Messages {
		switch m.State {
		case runtime.QueueQueued, runtime.QueueHeld:
			rows = append(rows, queueRow{id: m.ID, text: m.Message, held: m.State == runtime.QueueHeld, reason: m.HoldReason, release: v.SendNowID == m.ID})
		case runtime.QueueStarted:
			latest = m.RunID
		}
	}
	q := &c.queue
	q.rows.Set(rows)
	if id := q.editing.Peek(); id != "" && !slices.ContainsFunc(rows, func(r queueRow) bool { return r.id == id }) {
		q.editing.Set("")
	}
	if c.live.Peek() != nil || a.current.Peek() != c {
		return
	}
	if latest != "" && !c.loading.Peek() && !slices.ContainsFunc(c.turns.Peek(), func(t *turn) bool { return t.runID == latest && t.outcome.Peek() != outcomeUnfinished }) {
		a.load(c)
	}
	if len(rows) > 0 && !rows[0].held || latest != "" && v.LiveRunID == latest {
		rev := q.revision
		a.ui.After(400*time.Millisecond, func() {
			if q.revision == rev && a.current.Peek() == c && c.live.Peek() == nil {
				a.refreshQueue(c)
			}
		})
	}
}

func (a *app) queueView(c *chat) {
	q := &c.queue
	ui.Show(func() bool { return len(q.rows.Get()) != 0 }, func() {
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(140), s.Margin(0, 0, 6, 0)).Children(func() {
			ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.For(q.rows, func(row queueRow) queueRow { return row }, func(row queueRow) {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Padding(3, 8)).Children(func() {
						ui.Show(func() bool { return q.editing.Get() == row.id }, func() { a.editQueueRow(c, row) }, func() { a.queueRow(c, row) })
					})
				})
			})
		})
	})
}

func pageAction(title string, action func()) {
	ui.Row().Label(title).Role(ui.RoleButton).Style(styleRow, s.Width(s.Auto), s.NoShrink(true)).OnClick(action).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.TextColor(colSecondary))
	})
}

func (a *app) queueRow(c *chat, r queueRow) {
	title := "Queued"
	if r.held {
		title = "Held · " + strings.ReplaceAll(r.reason, "_", " ")
	}
	ui.Text(title).Style(s.FontSize(12), s.TextColor(colSecondary), s.MaxWidth(150), s.SingleLine(true))
	ui.Text(firstLine(r.text)).Tooltip(r.text).Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.SingleLine(true))
	id := c.id.Peek()
	if r.release {
		l := a.link(c)
		pageAction("Send now", func() {
			a.changeQueue(c, func(ctx context.Context, rt *runtime.Runtime) (runtime.QueuedMessage, error) {
				if err := a.ensureQueueHost(l); err != nil {
					return runtime.QueuedMessage{}, err
				}
				return rt.ReleaseQueue(ctx, id, r.id)
			}, nil)
		})
	}
	pageAction("Edit", func() { c.queue.draft.Set(r.text); c.queue.editing.Set(r.id) })
	iconButton(iconClose, "Discard queued message", 13, func() {
		a.changeQueue(c, func(ctx context.Context, rt *runtime.Runtime) (runtime.QueuedMessage, error) {
			return rt.DiscardQueuedMessage(ctx, id, r.id)
		}, nil)
	})
}

func (a *app) editQueueRow(c *chat, r queueRow) {
	q := &c.queue
	save := func() {
		id, text := c.id.Peek(), strings.TrimSpace(q.draft.Peek())
		a.changeQueue(c, func(ctx context.Context, rt *runtime.Runtime) (runtime.QueuedMessage, error) {
			return rt.EditQueuedMessage(ctx, id, r.id, text)
		}, func(err error) {
			if err == nil {
				q.editing.Set("")
			}
		})
	}
	ui.TextArea(q.draft).Lines(1, 3).OnTextKey(func(k ui.TextKey) bool {
		if k.Key == ui.KeyEnter && k.Mods == 0 {
			save()
			return true
		}
		return false
	}).Label("Queued message").Style(styleField, s.Grow(1), s.MinWidth(0)).Focus()
	pageAction("Save", save)
	pageAction("Cancel", func() { q.editing.Set("") })
}

// revealGoal scrolls to the turn of a queued message that started meanwhile. The latest one needs no
// scrolling: a chat opens at its end.
func (a *app) revealGoal(c *chat) {
	turns := c.turns.Peek()
	at := slices.IndexFunc(turns, func(t *turn) bool { return t.runID == c.goal })
	if c.goal == "" || at < 0 {
		return
	}
	c.goal = ""
	if at == len(turns)-1 {
		return
	}
	a.ui.After(0, func() {
		if a.current.Peek() == c && a.list != nil && a.list.Valid() {
			a.list.HoldPlace()
			a.list.ScrollTo(at, s.Start)
		}
	})
}
