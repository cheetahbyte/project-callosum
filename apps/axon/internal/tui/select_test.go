package tui

import (
	"strings"
	"testing"
)

func selectionOn(t *testing.T, lines []string, w, _ int, a, b cellPos, mode int) (*Transcript, *selection) {
	t.Helper()
	tr := NewTranscript(100, 1<<20)
	tr.Append(lines...)
	sel := &selection{w: w, mode: mode, moved: true}
	sel.a0, sel.a1 = tr.unitAt(a, mode, w)
	sel.c0, sel.c1 = tr.unitAt(b, mode, w)
	sel.update()
	return tr, sel
}

func TestSelectedTextOverWideCharactersAndStyles(t *testing.T) {
	lines := []string{
		styleBold + "日本語" + styleReset + " text  ",
		StyleError + "second" + styleReset + " line",
		"third",
	}
	tr, sel := selectionOn(t, lines, 40, 10, cellPos{0, 0, 3}, cellPos{1, 0, 3}, 1)
	if got, want := tr.selectedText(sel.lo, sel.hi, 40), "本語 text\nseco"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	tr, sel = selectionOn(t, lines, 40, 10, cellPos{0, 0, 2}, cellPos{2, 0, lineEnd}, 1)
	if got, want := tr.selectedText(sel.lo, sel.hi, 40), "本語 text\nsecond line\nthird"; got != want {
		t.Errorf("second cell of a wide character: got %q, want %q", got, want)
	}
	if strings.Contains(tr.selectedText(sel.lo, sel.hi, 40), "\x1b") {
		t.Error("copied text has an escape sequence")
	}
}

func TestSelectedTextBackwardsDragIsTheSameRange(t *testing.T) {
	lines := []string{"alpha beta", "gamma"}
	tr, fwd := selectionOn(t, lines, 40, 10, cellPos{0, 0, 6}, cellPos{1, 0, 1}, 1)
	_, back := selectionOn(t, lines, 40, 10, cellPos{1, 0, 1}, cellPos{0, 0, 6}, 1)
	if fwd.lo != back.lo || fwd.hi != back.hi {
		t.Fatalf("ranges differ: %+v %+v", fwd, back)
	}
	if got := tr.selectedText(fwd.lo, fwd.hi, 40); got != "beta\nga" {
		t.Errorf("got %q", got)
	}
}

func TestSelectedTextJoinsRowsCutAtTheViewportWidth(t *testing.T) {
	tr, sel := selectionOn(t, []string{"abcdefghij", "kl"}, 4, 10, cellPos{0, 0, 2}, cellPos{1, 0, 0}, 1)
	if got := tr.selectedText(sel.lo, sel.hi, 4); got != "cdefghij\nk" {
		t.Errorf("got %q", got)
	}
}

func TestSelectedTextJoinsContinuationRowsAndDropsGutters(t *testing.T) {
	lines := []string{
		"⏺ " + BodyMark + "one two three",
		ContMark + "  " + BodyMark + "four five",
		"  ⎿  " + BodyMark + "result",
		ContMark + "     " + BodyMark + "more",
		"",
		"+ added line",
	}
	tr, sel := selectionOn(t, lines, 40, 10, cellPos{0, 0, 0}, cellPos{5, 0, lineEnd}, 1)
	want := "one two three four five\nresult more\n\n+ added line"
	if got := tr.selectedText(sel.lo, sel.hi, 40); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := tr.metaAt(1); got != metaCont|2 {
		t.Errorf("meta of a continuation with a two cell gutter: %#x", got)
	}
	if got := tr.lineAt(0); strings.Contains(got, "990") {
		t.Errorf("a mark was stored: %q", got)
	}
}

func TestWordAndLineSelection(t *testing.T) {
	lines := []string{"call foo_bar(x) now", "next"}
	tr := NewTranscript(10, 1<<20)
	tr.Append(lines...)
	lo, hi := tr.unitAt(cellPos{0, 0, 7}, wordMode, 40)
	if got := tr.selectedText(lo, hi, 40); got != "foo_bar" {
		t.Errorf("word: %q", got)
	}
	lo, hi = tr.unitAt(cellPos{0, 0, 4}, wordMode, 40)
	if got := tr.selectedText(lo, hi, 40); got != "" {
		t.Errorf("a run of spaces trims to nothing: %q", got)
	}
	lo, hi = tr.unitAt(cellPos{0, 0, 12}, wordMode, 40)
	if got := tr.selectedText(lo, hi, 40); got != "(" {
		t.Errorf("punctuation: %q", got)
	}
	lo, hi = tr.unitAt(cellPos{0, 0, 3}, lineMode, 6)
	if got := tr.selectedText(lo, hi, 6); got != "call foo_bar(x) now" {
		t.Errorf("line over wrapped rows: %q", got)
	}
	tr.Append(ContMark+"  and more", "other")
	lo, hi = tr.unitAt(cellPos{1, 0, 0}, lineMode, 40)
	if got := tr.selectedText(lo, hi, 40); got != "next and more" {
		t.Errorf("a line selection covers the rows the renderer wrapped: %q", got)
	}
	tr2, sel := selectionOn(t, lines, 40, 10, cellPos{0, 0, 7}, cellPos{1, 0, 1}, wordMode)
	if got := tr2.selectedText(sel.lo, sel.hi, 40); got != "foo_bar(x) now\nnext" {
		t.Errorf("dragging after a double click extends by words: %q", got)
	}
}

func TestPosAtMapsScreenRowsToLines(t *testing.T) {
	tr := NewTranscript(10, 1<<20)
	tr.Append("abcdefgh", "xy", "last")
	tr.ScrollTop()
	tr.Scroll(1, 4, 3)
	pos, ok := tr.posAt(4, 3, 1, 0, false)
	if !ok || pos != (cellPos{0, 1, 1}) {
		t.Errorf("first row after a scroll: %+v %v", pos, ok)
	}
	if pos, _ = tr.posAt(4, 3, 0, 1, false); pos != (cellPos{1, 0, 0}) {
		t.Errorf("second row: %+v", pos)
	}
	if _, ok = tr.posAt(4, 6, 0, 5, false); ok {
		t.Error("a row below the text is not a cell")
	}
	if pos, ok = tr.posAt(4, 6, 0, 5, true); !ok || pos.seq != 2 || pos.col != lineEnd {
		t.Errorf("clamped: %+v", pos)
	}
}

func TestSelectionOverlayKeepsStyles(t *testing.T) {
	line := styleBold + "ab" + StyleError + "cd" + styleReset + "ef"
	tr := NewTranscript(10, 1<<20)
	tr.Append(line)
	sel := &selection{w: 20, mode: 1, moved: true, a0: cellPos{0, 0, 1}, a1: cellPos{0, 0, 1}, c0: cellPos{0, 0, 4}, c1: cellPos{0, 0, 4}}
	sel.update()
	rows, _ := tr.markedView(20, 5, nil, sel)
	if len(rows) != 1 {
		t.Fatalf("rows: %q", rows)
	}
	if got := plain(rows[0]); got != "abcdef" {
		t.Errorf("text changed: %q", got)
	}
	want := styleBold + "a" + styleSelected + "b" + StyleError + styleSelected + "cde" + styleReset + styleBold + StyleError + "f"
	if got := rows[0]; !strings.HasPrefix(got, styleBold+"a"+styleSelected+"b") || !strings.Contains(got, styleSelected+"cd") {
		t.Errorf("got %q, want something like %q", got, want)
	}
	if tr.lineAt(0) != line {
		t.Errorf("the stored line changed: %q", tr.lineAt(0))
	}
	var rev, on bool
	scan(rows[0], func(tk token) {
		if tk.kind == tokEsc {
			var s sgrState
			s.apply(tk.s)
			if tk.s == styleSelected {
				rev = true
			}
			if tk.s == styleReset || tk.s == styleSelectOff {
				rev = false
			}
			return
		}
		on = rev
		sel := tk.s == "b" || tk.s == "c" || tk.s == "d" || tk.s == "e"
		if sel != on {
			t.Errorf("cell %q: reverse %v, want %v", tk.s, on, sel)
		}
	})
}

func TestGridSelectionFromFrameRows(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	t.Setenv("AXON_HOME", t.TempDir())
	for _, start := range []bool{false, true} {
		name := "session"
		if start {
			name = "start"
		}
		t.Run(name, func(t *testing.T) {
			const w, h = 80, 24
			tr := NewTranscript(100, 1<<20)
			tr.Append("transcript")
			e := boxEditor("draft text")
			box, row, col := e.RenderBox(BoxWidth(w, start), 1)
			f := composeFrame(frameInput{
				w: w, h: h, tr: tr, start: start, box: box, boxRow: row, boxCol: col,
				hintLeft: "model", status: "directory",
			})
			cases := []struct {
				name string
				lo   cellPos
				hi   cellPos
				want string
			}{
				{"blank rows", cellPos{seq: f.boxY - 2}, cellPos{seq: f.boxY - 1, col: lineEnd}, ""},
				{"prompt", cellPos{seq: f.boxY + 1, col: f.boxX + boxIndent}, cellPos{seq: f.boxY + 1, col: f.boxX + boxIndent + 9}, "draft text"},
				{"hint", cellPos{seq: f.boxY + f.boxN}, cellPos{seq: f.boxY + f.boxN, col: lineEnd}, "model"},
				{"status", cellPos{seq: h - 1}, cellPos{seq: h - 1, col: lineEnd}, "directory"},
			}
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					if got := gridText(f.rows, c.lo, c.hi); got != c.want {
						t.Errorf("copied %q, want %q", got, c.want)
					}
					sel := &selection{grid: true, lo: c.lo, hi: c.hi, moved: true}
					marked := markGrid(f.rows, sel)
					before, after := screenText(f.rows), screenText(marked)
					for y := range f.rows {
						if c.want != "" && y == c.lo.seq && !strings.Contains(marked[y], styleSelected) {
							t.Errorf("selected text is not highlighted on row %d", y)
						}
						if after[y] != before[y] {
							t.Errorf("highlight changed row %d from %q to %q", y, before[y], after[y])
						}
						if strings.HasSuffix(f.rows[y], eraseLine) && !strings.HasSuffix(marked[y], eraseLine) {
							t.Errorf("highlight lost erase command on row %d", y)
						}
					}
				})
			}
		})
	}
}

func TestGridWordSelectionSkipsEraseCommand(t *testing.T) {
	t.Setenv("AXON_HOME", t.TempDir())
	rows := []string{"model" + eraseLine, eraseLine}
	for _, pos := range []cellPos{{seq: 0, col: 5}, {seq: 1}} {
		lo, hi := gridUnit(rows, pos, wordMode)
		if lo != pos || hi != pos {
			t.Errorf("word selection on a blank cell at %+v expanded to %+v through %+v", pos, lo, hi)
		}
	}
	lo, hi := gridUnit(rows, cellPos{col: 2}, wordMode)
	if got := gridText(rows, lo, hi); got != "model" {
		t.Errorf("copied word %q, want model", got)
	}
}

func TestSelectionOverlayOnWrappedRows(t *testing.T) {
	tr := NewTranscript(10, 1<<20)
	tr.Append("abcdefgh")
	sel := &selection{w: 3, mode: 1, moved: true, a0: cellPos{0, 0, 2}, a1: cellPos{0, 0, 2}, c0: cellPos{0, 1, 1}, c1: cellPos{0, 1, 1}}
	sel.update()
	rows, _ := tr.markedView(3, 5, nil, sel)
	if len(rows) != 3 || plain(rows[0]) != "abc" || plain(rows[1]) != "def" {
		t.Fatalf("rows: %q", rows)
	}
	if !strings.Contains(rows[0], "c") || !strings.Contains(rows[0], styleSelected+"c") || !strings.HasPrefix(rows[1], styleSelected+"de") {
		t.Errorf("the highlight must continue on the next row: %q", rows)
	}
	if strings.Contains(rows[2], "\x1b[7m") {
		t.Errorf("row 3 is not selected: %q", rows[2])
	}
}
