package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func inputs(texts ...string) []core.QueuedMessage {
	var out []core.QueuedMessage
	for _, t := range texts {
		out = append(out, core.QueuedMessage{Text: t, Display: t})
	}
	return out
}

func followUps(texts ...string) []core.QueuedMessage {
	in := inputs(texts...)
	for i := range in {
		in[i].FollowUp = true
	}
	return in
}

func queue(steering, followUps []core.QueuedMessage) []core.QueuedMessage {
	return append(slices.Clone(steering), followUps...)
}

func TestSubmitModeFor(t *testing.T) {
	enter, alt := tui.Key{Name: "enter"}, tui.Key{Name: "enter", Alt: true}
	cases := []struct {
		running bool
		k       tui.Key
		want    submitMode
	}{
		{true, enter, modeSteer},
		{true, alt, modeFollowUp},
		{false, enter, modeSend},
		{false, alt, modeSend},
	}
	for _, c := range cases {
		if got := submitModeFor(c.running, c.k); got != c.want {
			t.Errorf("running %v key %+v: mode %d, want %d", c.running, c.k, got, c.want)
		}
	}
}

func plainRow(s string) string {
	return strings.NewReplacer(tui.StyleDim, "", tui.StyleReset, "").Replace(s)
}

func TestQueueRowsLabelsAndOrder(t *testing.T) {
	rows := queueRows(queue(inputs("fix it"), followUps("then test")), 40, 5)
	var got []string
	for _, r := range rows {
		got = append(got, plainRow(r))
	}
	if want := []string{"This turn  fix it", "Next turn  then test"}; !slices.Equal(got, want) {
		t.Errorf("rows %q, want %q", got, want)
	}
}

func TestQueueRowsFitWidthAndCap(t *testing.T) {
	long := strings.Repeat("word ", 40)
	steering := inputs(long, "b", "c")
	next := followUps(long, "e", "f")
	for _, w := range []int{12, 20, 40, 100} {
		rows := queueRows(queue(steering, next), w, 5)
		if len(rows) != 5 {
			t.Fatalf("width %d: %d rows, want 5", w, len(rows))
		}
		if plainRow(rows[4]) != "+2 more" {
			t.Errorf("width %d: last row %q", w, plainRow(rows[4]))
		}
		for _, r := range rows {
			if uniseg.StringWidth(plainRow(r)) > w {
				t.Errorf("width %d: row %q is too wide", w, plainRow(r))
			}
		}
	}
	if rows := queueRows(queue(inputs("a", "b"), followUps("c", "d", "e")), 40, 5); len(rows) != 5 || strings.Contains(plainRow(rows[4]), "more") {
		t.Errorf("exactly the limit shows every message: %q", rows)
	}
	if rows := queueRows(nil, 40, 5); len(rows) != 0 {
		t.Errorf("empty queue shows %q", rows)
	}
}

func TestQueueRowsImageOnlyMessage(t *testing.T) {
	in := []core.QueuedMessage{{DisplayImages: make([]core.Image, 2)}}
	if got := plainRow(queueRows(in, 40, 5)[0]); got != "This turn  [Image #1] [Image #2]" {
		t.Errorf("row %q", got)
	}
}

func TestRestoredInputOrderSkipsBlankTexts(t *testing.T) {
	q := queue(inputs("first", "second"), followUps("", "third"))
	if got, _ := restoredInput(q, "typed", nil); got != "first\n\nsecond\n\nthird\n\ntyped" {
		t.Errorf("text %q", got)
	}
	if got, _ := restoredInput(q[:1], "  ", nil); got != "first" {
		t.Errorf("blank editor text: %q", got)
	}
}

func TestUndeliveredQueuedRestoresDraft(t *testing.T) {
	editor := tui.NewEditor(nil)
	editor.RestoreAttachments("draft [Image #1]", []core.Image{{Name: "draft"}})
	q := []core.QueuedMessage{
		{RequestID: 2, Display: "first [Image #1]", DisplayImages: []core.Image{{Name: "first"}}},
		{RequestID: 1, Display: "delivered", DisplayImages: []core.Image{{Name: "delivered"}}},
		{RequestID: 3, FollowUp: true, DisplayImages: []core.Image{{Name: "last"}}},
	}
	back := undeliveredQueued(q, []int64{3, 2})
	if len(back) != 2 {
		t.Fatalf("undelivered = %+v, want the two named messages", back)
	}
	restoreQueuedInput(editor, back)
	if got, want := editor.Text(), "first [Image #1]\n\n[Image #2]\n\ndraft [Image #3]"; got != want {
		t.Errorf("restored text %q, want %q", got, want)
	}
	var names []string
	for _, img := range editor.Attachments() {
		names = append(names, img.Name)
	}
	if want := []string{"first", "last", "draft"}; !slices.Equal(names, want) {
		t.Errorf("restored images %q, want %q", names, want)
	}
}

func TestUndeliveredQueuedReturnsNoneWithoutIDs(t *testing.T) {
	q := []core.QueuedMessage{{RequestID: 1, Display: "queued"}}
	if got := undeliveredQueued(q, nil); len(got) != 0 {
		t.Errorf("undelivered queue %v without IDs, want none", got)
	}
}

func TestRestoreInputsKeepsInlineImagePositions(t *testing.T) {
	u := &attachUI{editor: tui.NewEditor(nil)}
	u.editor.RestoreAttachments("draft [Image #1] end", []core.Image{{Name: "draft"}})
	restoreQueuedInput(u.editor, []core.QueuedMessage{
		{Display: "before [Image #1] after", DisplayImages: []core.Image{{Name: "first"}}},
		{Display: "[Image #2] then [Image #1]", DisplayImages: []core.Image{{Name: "second"}, {Name: "third"}}},
	})
	want := "before [Image #1] after\n\n[Image #3] then [Image #2]\n\ndraft [Image #4] end"
	if u.editor.Text() != want {
		t.Fatalf("restored text %q, want %q", u.editor.Text(), want)
	}
	if got := u.editor.Attachments(); len(got) != 4 || got[0].Name != "first" || got[1].Name != "second" || got[2].Name != "third" || got[3].Name != "draft" {
		t.Fatalf("restored images: %+v", got)
	}
	u.editor.Handle(tui.Key{Name: "home"})
	for range "draft " {
		u.editor.Handle(tui.Key{Name: "right"})
	}
	u.editor.Handle(tui.Key{Name: "delete"})
	if got := u.editor.Attachments(); len(got) != 3 || got[2].Name != "third" || strings.Contains(u.editor.Text(), "[Image #4]") {
		t.Fatalf("deleting restored marker: %q, %+v", u.editor.Text(), got)
	}
}

func TestRunHintDropsPartsWhenNarrow(t *testing.T) {
	cases := []struct {
		room   int
		queued bool
		want   string
	}{
		{100, false, "enter steer · alt+enter queue"},
		{29, false, "enter steer · alt+enter queue"},
		{28, false, "enter steer"},
		{11, false, "enter steer"},
		{10, false, ""},
		{100, true, "enter steer · alt+enter queue · alt+↑ edit queue"},
		{20, true, "alt+↑ edit queue"},
		{12, true, "enter steer"},
		{3, true, ""},
	}
	for _, c := range cases {
		if got := runHint(c.room, c.queued); got != c.want {
			t.Errorf("room %d queued %v: %q, want %q", c.room, c.queued, got, c.want)
		}
	}
}

func TestAltUpRecallsQueuedDraftsBeforeTheDraft(t *testing.T) {
	a := &attachUI{
		editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80, term: &tui.Terminal{},
		queueDraft: []core.QueuedMessage{{Display: "first"}, {Display: "second"}},
	}
	a.editor.SetText("draft")
	a.running = true
	if got := a.idleHint(""); !strings.Contains(got, "alt+↑ edit queue") {
		t.Fatalf("hint with waiting drafts = %q", got)
	}
	a.key(tui.Key{Name: "up", Alt: true})
	if got := a.idleHint(""); strings.Contains(got, "alt+↑") || len(a.queueDraft) != 0 {
		t.Errorf("after Alt+Up: hint %q, %d drafts waiting", got, len(a.queueDraft))
	}
	if got := a.editor.Text(); got != "first\n\nsecond\n\ndraft" {
		t.Errorf("editor text = %q, want %q", got, "first\n\nsecond\n\ndraft")
	}
}
