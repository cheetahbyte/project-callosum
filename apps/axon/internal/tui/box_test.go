package tui

import (
	"strings"
	"testing"
)

const testShade = "\x1b[48;5;255m"

func boxEditor(text string) *Editor {
	e := NewEditor(nil)
	e.SetText(text)
	return e
}

func TestRenderBoxRows(t *testing.T) {
	e := boxEditor("日本語日本語日本語日本語\nab")
	lines, row, col := e.RenderBox(16, 1)
	// 16 cells leave 10 for text, so the first line wraps after five wide characters.
	if len(lines) != 1+4+1 {
		t.Fatalf("got %d rows, want the top edge, 4 editor rows, and the bottom edge:\n%q", len(lines), lines)
	}
	for i, l := range lines {
		if w := displayWidth(l); w != 16 {
			t.Errorf("row %d is %d cells wide, want 16", i, w)
		}
		if strings.Contains(l, "48;") {
			t.Errorf("row %d has a background: %q", i, l)
		}
	}
	got := plainAll(lines)
	if got[0] != "╭──────────────╮" || got[len(got)-1] != "╰──────────────╯" {
		t.Errorf("edges %q ... %q", got[0], got[len(got)-1])
	}
	if !strings.HasPrefix(got[1], "│ ❯ 日本語日本") || !strings.HasSuffix(got[1], " │") {
		t.Errorf("first row has the prompt: %q", got[1])
	}
	for _, r := range got[2:5] {
		if !strings.HasPrefix(r, "│   ") || !strings.HasSuffix(r, " │") {
			t.Errorf("continuation rows align under the text: %q", r)
		}
	}
	if row != 4 || col != boxIndent+2 {
		t.Errorf("cursor at %d,%d, want 4,6", row, col)
	}
	if !strings.Contains(got[2], "語日本語日") || !strings.Contains(got[3], "本語") || !strings.Contains(got[4], "ab") {
		t.Errorf("wrapped text lost: %q", got[1:5])
	}
	if !strings.HasPrefix(lines[0], styleDim) || !strings.Contains(lines[1], styleDim+"❯") {
		t.Errorf("the border and the prompt are dim: %q %q", lines[0], lines[1])
	}
}

func TestRenderBoxKeepsRightPadding(t *testing.T) {
	lines, _, _ := boxEditor(strings.Repeat("x", 40)).RenderBox(20, 1)
	if got := plainAll(lines[1:2])[0]; got != "│ ❯ "+strings.Repeat("x", 14)+" │" {
		t.Errorf("got %q", got)
	}
	if got := plainAll(lines[2:3])[0]; got != "│   "+strings.Repeat("x", 14)+" │" {
		t.Errorf("got %q", got)
	}
}

func TestRenderBoxCursorAmongWideCharacters(t *testing.T) {
	for _, w := range []int{20, 40, 80} {
		e := boxEditor("日本a")
		_, row, col := e.RenderBox(w, 1)
		if row != 1 || col != boxIndent+5 {
			t.Errorf("width %d: cursor at %d,%d, want 1,%d", w, row, col, boxIndent+5)
		}
		e.Handle(Key{Name: "left"})
		if _, _, col = e.RenderBox(w, 1); col != boxIndent+4 {
			t.Errorf("width %d: cursor column %d, want %d", w, col, boxIndent+4)
		}
		e.Handle(Key{Name: "left"})
		if _, _, col = e.RenderBox(w, 1); col != boxIndent+2 {
			t.Errorf("width %d: cursor column %d, want %d", w, col, boxIndent+2)
		}
	}
}

func TestRenderBoxMatchesRenderCursor(t *testing.T) {
	for _, text := range []string{"", "abc", "日本語日本語日本語", "a\n\nb", strings.Repeat("x", 30) + "\n" + strings.Repeat("語", 20)} {
		for _, w := range []int{8, 20, 41} {
			e := boxEditor(text)
			_, r1, c1 := e.Render(w)
			_, r2, c2 := e.RenderBox(w+3, 1)
			if r2 != r1+1 || c2 != c1+2 {
				t.Errorf("%q at %d: Render cursor %d,%d, RenderBox %d,%d", text, w, r1, c1, r2, c2)
			}
		}
	}
}

func TestRenderBoxPlaceholder(t *testing.T) {
	lines, row, col := NewEditor(nil).RenderBox(60, 1)
	if len(lines) != 3 || !strings.Contains(lines[1], "Ask anything…") {
		t.Fatalf("got %q", lines)
	}
	if row != 1 || col != boxIndent {
		t.Errorf("cursor at %d,%d, want 1,%d", row, col, boxIndent)
	}
	lines, _, _ = boxEditor("hi").RenderBox(60, 1)
	if strings.Contains(lines[1], "Ask anything") {
		t.Error("placeholder shown over text")
	}
}

func TestRenderBoxHidesControlCharacters(t *testing.T) {
	lines, _, _ := boxEditor("a\x1b[2Jb").RenderBox(40, 1)
	if strings.Contains(lines[1], "\x1b[2J") {
		t.Errorf("control sequence reached the box: %q", lines[1])
	}
}

func TestBoxRowsFitEveryWidth(t *testing.T) {
	for _, text := range []string{"", "hi", "日本語日本語日本語", strings.Repeat("word ", 30), "a\nb\nc"} {
		for w := 1; w <= 200; w++ {
			lines, row, col := boxEditor(text).RenderBox(w, 1)
			for i, l := range lines {
				if got := displayWidth(l); got > w {
					t.Fatalf("%q width %d row %d is %d cells: %q", text, w, i, got, l)
				}
			}
			if w >= boxMinWidth && (row < 1 || row >= len(lines)-1 || col >= w) {
				t.Fatalf("%q width %d: cursor %d,%d outside the box", text, w, row, col)
			}
		}
	}
}

func TestBoxEdgesAndSeparator(t *testing.T) {
	if got := plain(boxSeparator(8)); got != "├──────┤" {
		t.Errorf("separator %q", got)
	}
	if got := plain(boxTop(2)); got != "╭╮" {
		t.Errorf("narrowest top edge %q", got)
	}
	if displayWidth(boxTop(1)) != 1 || displayWidth(boxBottom(0)) != 0 {
		t.Error("edges never exceed the width")
	}
}

func TestFillRow(t *testing.T) {
	cases := []struct {
		name, row string
		width     int
		want      string
	}{
		{"shaded row", testShade + "ab" + styleReset, 10, testShade + "ab" + eraseLine + styleReset},
		{"truecolor", "\x1b[48;2;1;2;3mab" + styleReset, 10, "\x1b[48;2;1;2;3mab" + eraseLine + styleReset},
		{"no background", "\x1b[35mab" + styleReset, 10, "\x1b[35mab" + styleReset},
		{"plain", "ab", 10, "ab"},
		{"full width", testShade + "abcd" + styleReset, 4, testShade + "abcd" + styleReset},
		{"background reset", testShade + "a\x1b[49mb" + styleReset, 10, testShade + "a\x1b[49mb" + styleReset},
		{"reset all", testShade + "a" + styleReset + "b", 10, testShade + "a" + styleReset + "b"},
		{"foreground 48 lookalike", "\x1b[38;5;48mab" + styleReset, 10, "\x1b[38;5;48mab" + styleReset},
		{"bright background", "\x1b[102mab" + styleReset, 10, "\x1b[102mab" + eraseLine + styleReset},
		{"open style", testShade + "ab", 10, testShade + "ab" + eraseLine + styleReset},
		{"wide characters count by cells", testShade + "日本" + styleReset, 4, testShade + "日本" + styleReset},
	}
	for _, c := range cases {
		if got := fillRow(c.row, c.width); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestBoxRowsSplitIntoOneRow(t *testing.T) {
	row := boxRow("日本語", 20, true)
	rows, widths := splitRows(row, 20)
	if len(rows) != 1 || rows[0] != row || widths[0] != 20 {
		t.Errorf("rows %q widths %v", rows, widths)
	}
}

func TestHintRow(t *testing.T) {
	left, right := styleDim+"~/axon:main"+styleDimOff, styleDim+"/ commands"+styleDimOff
	line := HintRow(40, left, right)
	if got := plain(line); got != "~/axon:main"+strings.Repeat(" ", 40-11-10)+"/ commands" || displayWidth(line) != 40 {
		t.Errorf("got %q (%d cells)", got, displayWidth(line))
	}
	if !strings.HasSuffix(line, right) || !strings.HasPrefix(line, left) {
		t.Errorf("got %q", line)
	}
	if got := plain(HintRow(22, left, right)); got != "/ commands" {
		t.Errorf("the left side gives way to the right one: %q", got)
	}
	if got := HintRow(14, left, right); displayWidth(got) > 14 {
		t.Errorf("right side not cut: %q", got)
	}
	if got := plain(HintRow(40, left, "")); got != "~/axon:main" {
		t.Errorf("got %q", got)
	}
	for w := 1; w <= 200; w++ {
		for _, r := range []string{"", right, strings.Repeat("x", 150)} {
			want := w
			if w < boxMinWidth {
				want = max(1, w-1)
			}
			if got := displayWidth(HintRow(w, left, r)); got > want {
				t.Errorf("width %d: row of %d cells", w, got)
			}
		}
	}
}

func TestUserBlock(t *testing.T) {
	lines := UserBlock("hi\n日本語日本語日本語", 13, testShade)
	// 13 cells leave 9 for text, so the second line wraps after four wide characters.
	if len(lines) != 4 {
		t.Fatalf("got %d rows: %q", len(lines), lines)
	}
	for i, l := range lines {
		if !strings.HasPrefix(l, testShade) || !strings.HasSuffix(l, styleReset) || strings.Contains(l, "┃") {
			t.Errorf("row %d lacks the shade or final reset, or has a bar: %q", i, l)
		}
		if w := displayWidth(l); w != 13 {
			t.Errorf("row %d is %d cells wide, want 13", i, w)
		}
	}
	got := plainAll(lines)
	if !strings.HasPrefix(got[0], "❯ hi") {
		t.Errorf("first row has the prompt: %q", got[0])
	}
	for _, r := range got[1:] {
		if !strings.HasPrefix(r, "  ") || strings.HasPrefix(r, "> ") {
			t.Errorf("continuation rows align under the text: %q", got)
		}
	}
	if !strings.Contains(lines[1], "日本語日") || !strings.Contains(lines[2], "本語日本") || !strings.Contains(lines[3], "語") {
		t.Errorf("wrapped text lost: %q", lines)
	}
}

func TestUserBlockWithoutShade(t *testing.T) {
	lines := UserBlock("hi", 40, "")
	if len(lines) != 1 || lines[0] != styleDim+"❯"+styleDimOff+" "+BodyMark+"hi"+styleReset {
		t.Errorf("got %q", lines)
	}
}

func TestUserBlockHidesControlCharacters(t *testing.T) {
	for _, l := range UserBlock("a\x1b[2J\x07b\tc", 40, testShade) {
		if strings.Contains(l, "\x1b[2J") || strings.Contains(l, "\x07") {
			t.Errorf("control character reached the block: %q", l)
		}
	}
}

func TestUserBlockBlankLines(t *testing.T) {
	if got := len(UserBlock("a\n\nb", 40, testShade)); got != 3 {
		t.Errorf("got %d rows, want 3", got)
	}
}

func TestSafeLineClosesStyleOnce(t *testing.T) {
	cases := map[string]string{
		"plain":                      "plain",
		"\x1b[1mb":                   "\x1b[1mb\x1b[0m",
		"\x1b[1mb\x1b[0m":            "\x1b[1mb\x1b[0m",
		"\x1b[1mb\x1b[0m\x1b[3mi":    "\x1b[1mb\x1b[0m\x1b[3mi\x1b[0m",
		testShade + "x" + styleReset: testShade + "x" + styleReset,
	}
	for in, want := range cases {
		if got := safeLine(in); got != want {
			t.Errorf("safeLine(%q) = %q, want %q", in, got, want)
		}
	}
	if got := safeLine(boxRow("x", 20, true)); displayWidth(got) != 20 {
		t.Errorf("a committed box row is not full width: %q", got)
	}
}

func TestRenderBoxMinimumTextRows(t *testing.T) {
	empty, row, col := NewEditor(nil).RenderBox(40, 3)
	if len(empty) != 1+3+1 || row != 1 || col != boxIndent {
		t.Fatalf("%d rows, cursor %d,%d", len(empty), row, col)
	}
	if !strings.Contains(empty[1], "Ask anything") {
		t.Errorf("the placeholder is on the first text row: %q", empty[1])
	}
	for _, i := range []int{2, 3} {
		if want := boxRow("", 40, false); empty[i] != want {
			t.Errorf("row %d is not an empty row: %q", i, empty[i])
		}
	}
	long, row, _ := boxEditor("a\nb\nc\nd\ne").RenderBox(40, 3)
	if len(long) != 1+5+1 || row != 5 {
		t.Errorf("a box with more text than the minimum grows: %d rows, cursor row %d", len(long), row)
	}
	one, _, _ := boxEditor("hi").RenderBox(40, 1)
	if len(one) != 1+1+1 {
		t.Errorf("%d rows", len(one))
	}
}
