package tui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestPickerSelectValueStartsOnItem(t *testing.T) {
	p := NewPicker("Level", []Item{{Label: "low", Value: "low"}, {Label: "medium", Value: "medium"}, {Label: "high", Value: "high"}})
	p.SelectValue("medium")
	if it, done := p.Handle(Key{Name: "enter"}); !done || it == nil || it.Value != "medium" {
		t.Fatalf("got %+v %v, want medium", it, done)
	}
	p = NewPicker("Level", []Item{{Label: "low", Value: "low"}})
	p.SelectValue("missing")
	if it, _ := p.Handle(Key{Name: "enter"}); it == nil || it.Value != "low" {
		t.Fatalf("got %+v, want low", it)
	}
}

func modelPicker(n int) *Picker {
	var items []Item
	for i := 0; i < n; i++ {
		prov := "openai"
		if i%2 == 1 {
			prov = "anthropic"
		}
		items = append(items, Item{Label: fmt.Sprintf("model-%02d", i), Detail: prov, Alias: prov + "/" + fmt.Sprintf("model-%02d", i), Value: "v", Right: "500k", Mark: i == 2})
	}
	p := NewPicker("Model", items)
	p.SetPlaceholder("Filter models…")
	return p
}

func TestPickerPanelHasTitleRowAndNoMarker(t *testing.T) {
	p := modelPicker(14)
	rows := p.RenderMenu(80, 20)
	if len(rows) != 11 {
		t.Fatalf("%d rows, want title and ten entries", len(rows))
	}
	got := panelPlain(rows)
	if !strings.HasPrefix(got[0], "Model") || !strings.HasSuffix(got[0], "14/14") {
		t.Errorf("title row %q", got[0])
	}
	if !strings.Contains(rows[0], styleBold+"Model"+styleBoldOff) || !strings.Contains(rows[0], styleDim+"14/14") {
		t.Errorf("title bold, count dim: %q", rows[0])
	}
	for _, r := range got {
		if strings.Contains(r, "> ") {
			t.Errorf("marker in %q", r)
		}
	}
	if sel := selectedRows(rows); !reflect.DeepEqual(sel, []int{1}) {
		t.Errorf("selected %v", sel)
	}
	for _, r := range rows {
		if displayWidth(r) != 80 {
			t.Errorf("row %q is %d cells", r, displayWidth(r))
		}
	}
}

func TestPickerTitleCountOnlyWhenFilteredOrLonger(t *testing.T) {
	p := modelPicker(5)
	if got := panelPlain(p.RenderMenu(60, 20))[0]; strings.Contains(got, "/") {
		t.Errorf("short unfiltered list shows a count: %q", got)
	}
	p.Handle(cr('0'))
	p.Handle(cr('1'))
	got := panelPlain(p.RenderMenu(60, 20))
	if !strings.HasSuffix(got[0], "1/5") || len(got) != 2 {
		t.Errorf("filtered: %q", got)
	}
	if p.Filter() != "01" {
		t.Errorf("filter %q", p.Filter())
	}
	p.Handle(Key{Name: "backspace"})
	if got := panelPlain(p.RenderMenu(60, 20)); !strings.HasSuffix(got[0], "5/5") && len(got) != 6 {
		t.Errorf("after backspace: %q", got)
	}
}

func TestPickerFilterMatchesProviderThroughAlias(t *testing.T) {
	p := modelPicker(6)
	for _, r := range "anthropic/model-03" {
		p.Handle(cr(r))
	}
	if got := len(p.matches); got != 1 {
		t.Errorf("%d matches", got)
	}
}

func TestPickerNoMatchesRow(t *testing.T) {
	p := modelPicker(3)
	p.Handle(cr('z'))
	rows := p.RenderMenu(60, 20)
	got := panelPlain(rows)
	if len(got) != 2 || got[1] != "No matches" || !strings.HasSuffix(got[0], "0/3") {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(rows[1], styleDim+"No matches") {
		t.Errorf("not dim: %q", rows[1])
	}
	if it, done := p.Handle(ck("enter")); it != nil || done {
		t.Error("enter without a match must do nothing")
	}
}

func TestPickerColumnsAlignWithWideCharsAndTruncate(t *testing.T) {
	p := NewPicker("Model", []Item{
		{Label: "a", Detail: "openai", Right: "500k"},
		{Label: "日本語モデル", Detail: "anthropic", Right: "1.0M", Mark: true},
		{Label: strings.Repeat("x", 80), Detail: "p", Right: "8k"},
	})
	rows := p.RenderMenu(50, 10)
	got := panelPlain(rows)
	col := func(r, sub string) int {
		i := strings.Index(r, sub)
		if i < 0 {
			t.Fatalf("missing %q in %q", sub, r)
		}
		return displayWidth(r[:i])
	}
	if col(got[1], "openai") != col(got[2], "anthropic") || col(got[2], "anthropic") != col(got[3], "p ") {
		t.Errorf("provider column not aligned: %q", got)
	}
	for _, r := range rows {
		if displayWidth(r) != 50 {
			t.Errorf("row %q is %d cells", r, displayWidth(r))
		}
	}
	for _, r := range got[1:3] {
		if !strings.HasSuffix(r, "500k") && !strings.HasSuffix(r, "1.0M") {
			t.Errorf("right column at the right end: %q", r)
		}
	}
	if !strings.Contains(got[3], "…") || !strings.HasSuffix(got[3], "8k") {
		t.Errorf("long name cut, note kept: %q", got[3])
	}
	if !strings.Contains(plain(rows[2]), "● ") || strings.Contains(plain(rows[1]), "●") {
		t.Errorf("mark on the marked row only: %q", panelPlain(rows))
	}
}

func TestPickerRightColumnDropsWhenItDoesNotFit(t *testing.T) {
	p := NewPicker("Resume session", []Item{{Label: strings.Repeat("word ", 20), Right: "yesterday"}})
	got := panelPlain(p.RenderMenu(24, 5))
	if strings.Contains(got[1], "yesterday") || !strings.Contains(got[1], "…") {
		t.Errorf("narrow panel: %q", got)
	}
	got = panelPlain(p.RenderMenu(70, 5))
	if !strings.HasSuffix(got[1], "yesterday") || !strings.Contains(got[1], "…") {
		t.Errorf("wide panel: %q", got)
	}
}

func TestPickerCurrentMarkIsDotOrDimNote(t *testing.T) {
	p := NewPicker("Thinking level", levelItemsForTest())
	rows := p.RenderMenu(60, 10)
	got := panelPlain(rows)
	if !strings.HasSuffix(got[2], "current") || strings.HasSuffix(got[1], "current") {
		t.Errorf("got %q", got)
	}
	if !strings.Contains(rows[2], styleDim+"current") {
		t.Errorf("current is dim: %q", rows[2])
	}
}

func levelItemsForTest() []Item {
	return []Item{{Label: "low"}, {Label: "medium", Right: "current"}, {Label: "high"}}
}

func TestPickerPageKeysMoveByVisibleRows(t *testing.T) {
	p := modelPicker(30)
	p.RenderMenu(60, 20)
	p.Handle(ck("pagedown"))
	if p.sel != 10 {
		t.Errorf("pagedown: %d", p.sel)
	}
	p.Handle(ck("pagedown"))
	p.Handle(ck("pagedown"))
	p.Handle(ck("pagedown"))
	if p.sel != 29 {
		t.Errorf("clamped at the end: %d", p.sel)
	}
	p.RenderMenu(60, 6)
	p.Handle(ck("pageup"))
	if p.sel != 24 {
		t.Errorf("pageup with five rows: %d", p.sel)
	}
}

func TestPickerRoomLimits(t *testing.T) {
	p := modelPicker(14)
	p.Move(12)
	for _, room := range []int{1, 2, 3, 6} {
		rows := p.RenderMenu(60, room)
		if len(rows) > room {
			t.Errorf("room %d: %d rows", room, len(rows))
		}
		if len(selectedRows(rows)) != 1 {
			t.Errorf("room %d: selection not visible: %q", room, panelPlain(rows))
		}
	}
	if rows := p.RenderMenu(60, 0); len(rows) != 0 {
		t.Errorf("room 0: %d rows", len(rows))
	}
}

func TestPickerPanelHasNoBackground(t *testing.T) {
	rows := modelPicker(4).RenderMenu(60, 10)
	for i, r := range rows {
		if strings.Contains(r, "\x1b[48") || strings.Contains(r, "\x1b[4") {
			t.Errorf("background on a row: %q", r)
		}
		if (i == 1) != strings.Contains(r, wantSelect) {
			t.Errorf("row %d highlight: %q", i, r)
		}
	}
}

func TestPickerPanelNeverExceedsWidth(t *testing.T) {
	for w := 1; w <= 90; w++ {
		for _, room := range []int{1, 2, 12} {
			for _, r := range modelPicker(14).RenderMenu(w, room) {
				if displayWidth(r) > w {
					t.Fatalf("width %d: row %q is %d cells", w, r, displayWidth(r))
				}
			}
		}
	}
}

func TestFilterBoxShowsFilterOrPlaceholder(t *testing.T) {
	lines, row, col := FilterBox("", "Filter models…", 60, 1)
	if got := plainAll(lines); !strings.HasPrefix(got[1], "│ ❯ Filter models…") || row != 1 || col != boxIndent {
		t.Errorf("empty: %q row %d col %d", got, row, col)
	}
	if !strings.Contains(lines[1], styleDim+"Filter models…") {
		t.Errorf("placeholder dim: %q", lines[1])
	}
	lines, _, col = FilterBox("gpt", "Filter models…", 60, 1)
	if got := plainAll(lines); !strings.HasPrefix(got[1], "│ ❯ gpt ") || col != boxIndent+3 || len(lines) != len(box(1)) {
		t.Errorf("filter: %q col %d", got, col)
	}
	empty, _, _ := NewEditor(nil).RenderBox(60, 1)
	if len(empty) != len(lines) {
		t.Errorf("filter box has %d rows, input box %d", len(lines), len(empty))
	}
}

func pickerFrame(w, h int, start bool, panel Panel) frame {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 40; i++ {
		tr.Append("line")
	}
	return composeFrame(frameInput{
		w: w, h: h, tr: tr, start: start, header: StartHeader(w, "dev", false),
		box: box(1), boxRow: 1, menu: panel, status: "S",
	})
}

func TestSessionFramePickerSitsAboveBoxAndLeavesBoxUnchanged(t *testing.T) {
	closed := pickerFrame(100, 30, false, nil)
	open := pickerFrame(100, 30, false, modelPicker(14))
	if open.viewH != closed.viewH-12 || open.curRow != closed.curRow {
		t.Errorf("viewport %d -> %d, cursor %d -> %d", closed.viewH, open.viewH, closed.curRow, open.curRow)
	}
	for i := open.curRow; i < len(open.rows); i++ {
		if open.rows[i] != closed.rows[i] {
			t.Errorf("row %d of the box, hint, or status changed", i)
		}
	}
	rows := screenText(open.rows)
	ta := rowIndex(rows, "Ta")
	if !strings.HasPrefix(rows[ta-12], "  │   Model") || !strings.Contains(rows[ta-12], "14/14") || !strings.HasPrefix(rows[ta-13], "  ╭") || !strings.HasPrefix(rows[ta-1], "  ├") {
		t.Errorf("the panel is not framed above the box: %q", rows[ta-13:ta+1])
	}
	if hint := rows[ta+2]; strings.Contains(hint, "Model") {
		t.Errorf("panel below the hint row: %q", hint)
	}
}

func TestStartFramePickerOverlaysRowsAboveBox(t *testing.T) {
	closed := pickerFrame(120, 60, true, nil)
	open := pickerFrame(120, 60, true, modelPicker(14))
	if closed.curRow != open.curRow || len(closed.rows) != len(open.rows) {
		t.Fatalf("the picker moved the box: %d -> %d", closed.curRow, open.curRow)
	}
	first := closed.curRow - 2
	for i := range open.rows {
		inPanel := i >= first-11 && i <= first+1
		if !inPanel && open.rows[i] != closed.rows[i] {
			t.Errorf("row %d outside the panel changed", i)
		}
		if inPanel && open.rows[i] == closed.rows[i] {
			t.Errorf("row %d not overlaid", i)
		}
	}
	title := screenText(open.rows)[first-10]
	if !strings.Contains(title, "Model") {
		t.Errorf("title row %q", title)
	}
}

func TestFramesWithPickersAndQuestionsNeverExceedWidth(t *testing.T) {
	q := NewChoice(core.Prompt{Header: "H", Question: strings.Repeat("long question ", 12), Multi: true,
		Choices: []core.Choice{{Label: "日本語", Description: "desc"}, {Label: "b"}}})
	panels := map[string]func() Panel{
		"model":  func() Panel { return modelPicker(14) },
		"filter": func() Panel { p := modelPicker(14); p.Handle(cr('z')); return p },
		"ask":    func() Panel { return q },
	}
	for name, mk := range panels {
		for _, size := range [][2]int{{165, 60}, {100, 30}, {60, 16}, {30, 10}} {
			for _, start := range []bool{false, true} {
				f := pickerFrame(size[0], size[1], start, mk())
				if len(f.rows) != size[1] {
					t.Errorf("%s %v start=%v: %d rows", name, size, start, len(f.rows))
				}
				for _, r := range f.rows {
					if w := displayWidth(strings.ReplaceAll(r, eraseLine, "")); w > size[0] {
						t.Errorf("%s %v start=%v: row of %d cells: %q", name, size, start, w, r)
					}
				}
			}
		}
	}
}

func TestSessionFrameTallQuestionUsesViewportHeight(t *testing.T) {
	p := core.Prompt{Header: "H", Question: strings.Repeat("word ", 60)}
	for i := 0; i < 20; i++ {
		p.Choices = append(p.Choices, core.Choice{Label: fmt.Sprintf("opt%02d", i)})
	}
	c := NewChoice(p)
	f := pickerFrame(60, 24, false, c)
	if f.viewH != minViewport {
		t.Errorf("viewport %d, want %d", f.viewH, minViewport)
	}
	rows := screenText(f.rows)
	if i := rowIndex(rows, "pad"); i < 0 || len(f.rows) != 24 {
		t.Errorf("frame %q", rows)
	}
	for i := 0; i < 5; i++ {
		_, _, _ = c.Handle(ck("down"))
	}
	f = pickerFrame(60, 24, false, c)
	if got := strings.Join(screenText(f.rows), "\n"); !strings.Contains(got, "opt05") {
		t.Errorf("selected option not visible:\n%s", got)
	}
}
