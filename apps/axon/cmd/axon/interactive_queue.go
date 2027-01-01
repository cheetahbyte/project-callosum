package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

const maxQueueRows = 5

type submitMode int

const (
	modeSend submitMode = iota
	modeSteer
	modeFollowUp
)

// submitModeFor is what a submitted prompt does: with a run active, Enter
// steers and Alt+Enter queues a follow-up; otherwise either sends it.
func submitModeFor(running bool, k tui.Key) submitMode {
	switch {
	case !running:
		return modeSend
	case k.Alt:
		return modeFollowUp
	}
	return modeSteer
}

// queueRows is one dim row per waiting message of all, in delivery order,
// labelled with its kind and cut to width cells. More than limit rows end in
// a row that counts the rest.
func queueRows(all []core.QueuedMessage, width, limit int) []string {
	return labelledRows(all, width, limit, func(in core.QueuedMessage) string {
		if in.FollowUp {
			return "Next turn  "
		}
		return "This turn  "
	})
}

func labelledRows(all []core.QueuedMessage, width, limit int, label func(core.QueuedMessage) string) []string {
	shown := all
	if len(all) > limit {
		shown = all[:limit-1]
	}
	rows := make([]string, 0, len(shown)+1)
	for _, in := range shown {
		rows = append(rows, tui.Truncate(tui.StyleDim+label(in)+tui.StyleReset+cleanLine(queueLabel(in)), max(0, width)))
	}
	if len(shown) < len(all) {
		rows = append(rows, tui.StyleDim+"+"+strconv.Itoa(len(all)-len(shown))+" more"+tui.StyleReset)
	}
	return rows
}

// removeQueued takes a delivered request out of the local queue. A zero
// request ID is not associated with a client request.
func removeQueued(queue []core.QueuedMessage, reqID int64) []core.QueuedMessage {
	if reqID != 0 {
		for i, q := range queue {
			if q.RequestID == reqID {
				return slices.Delete(queue, i, i+1)
			}
		}
	}
	return queue
}

// undeliveredQueued returns the messages named by the operation result, in
// local queue order regardless of the order of the request IDs.
func undeliveredQueued(queue []core.QueuedMessage, ids []int64) []core.QueuedMessage {
	if len(ids) == 0 {
		return nil
	}
	want := make(map[int64]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var back []core.QueuedMessage
	for _, q := range queue {
		if want[q.RequestID] {
			back = append(back, q)
		}
	}
	return back
}

// restoreQueuedInput prepends waiting messages to the draft with their images.
func restoreQueuedInput(editor *tui.Editor, inputs []core.QueuedMessage) {
	text, imgs := restoredInput(inputs, editor.Text(), editor.Attachments())
	editor.RestoreAttachments(text, imgs)
}

// restoredInput merges unsent messages and the draft, renumbering their
// inline markers so each still refers to its original image.
func restoredInput(inputs []core.QueuedMessage, current string, images []core.Image) (string, []core.Image) {
	var parts []string
	var out []core.Image
	add := func(text string, imgs []core.Image) {
		text = attach.WithImageMarkers(text, len(imgs))
		var replacements []string
		for i, img := range imgs {
			label := ""
			if len(out) < attach.MaxCount {
				out = append(out, img)
				label = img.Chip(len(out))
			}
			replacements = append(replacements, img.Chip(i+1), label)
		}
		if len(replacements) > 0 {
			text = strings.NewReplacer(replacements...).Replace(text)
		}
		if strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	for _, in := range inputs {
		add(in.Display, in.DisplayImages)
	}
	add(current, images)
	return strings.Join(parts, "\n\n"), out
}

var (
	runHints       = []string{"enter steer · alt+enter queue", "enter steer"}
	queuedRunHints = []string{"enter steer · alt+enter queue · alt+↑ edit queue", "alt+↑ edit queue", "enter steer"}
)

// runHint is the longest hint for the keys that apply while a run is active
// that fits room cells, or none. With messages waiting it adds the key that
// takes them back.
func runHint(room int, queued bool) string {
	hints := runHints
	if queued {
		hints = queuedRunHints
	}
	for _, h := range hints {
		if uniseg.StringWidth(h) <= room {
			return h
		}
	}
	return ""
}

// hasQueued reports whether messages wait for this client: in the run's
// queue, or taken back but not yet fitted into the editor.
func (a *attachUI) hasQueued() bool { return len(a.queued) > 0 || len(a.queueDraft) > 0 }
