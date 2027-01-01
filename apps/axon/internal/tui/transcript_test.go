package tui

import (
	"fmt"
	"strings"
	"testing"
)

func lineN(i int) string { return fmt.Sprintf("line %d", i) }

func fill(t *Transcript, n int) {
	for i := 0; i < n; i++ {
		t.Append(lineN(i))
	}
}

func TestRingLineCapDropsOldest(t *testing.T) {
	tr := NewTranscript(5, 1<<20)
	fill(tr, 12)
	if tr.Len() != 5 || tr.base != 7 {
		t.Fatalf("len %d base %d, want 5 and 7", tr.Len(), tr.base)
	}
	for i := 0; i < 5; i++ {
		if got := tr.r.at(i); got != lineN(7+i) {
			t.Errorf("slot %d holds %q", i, got)
		}
	}
	if len(tr.r.buf) > 5 {
		t.Errorf("backing array grew to %d slots", len(tr.r.buf))
	}
}

func TestRingByteCapAndAccounting(t *testing.T) {
	tr := NewTranscript(1000, 30)
	for i := 0; i < 10; i++ {
		tr.Append("0123456789")
	}
	if tr.Bytes() != 30 || tr.Len() != 3 {
		t.Fatalf("bytes %d len %d, want 30 and 3", tr.Bytes(), tr.Len())
	}
	tr.Append("abcdefghijklmnopqrstuvwxyz")
	if tr.Bytes() != 26 || tr.Len() != 1 {
		t.Errorf("a long line left %d bytes in %d lines", tr.Bytes(), tr.Len())
	}
	sum := 0
	for i := 0; i < tr.Len(); i++ {
		sum += len(tr.r.at(i))
	}
	if sum != tr.Bytes() {
		t.Errorf("accounted %d bytes, lines hold %d", tr.Bytes(), sum)
	}
}

func TestRingDroppedSlotsAreCleared(t *testing.T) {
	tr := NewTranscript(3, 1<<20)
	fill(tr, 3)
	tr.Append("x")
	empty := 0
	for _, s := range tr.r.buf {
		if s == "" {
			empty++
		}
	}
	if empty != 0 || tr.r.buf[0] != "x" {
		t.Errorf("buffer %q", tr.r.buf)
	}
	tr.Reset()
	if tr.r.buf != nil || tr.Len() != 0 || tr.Bytes() != 0 {
		t.Error("reset kept the backing array")
	}
}

func TestAppendSplitsNewlinesAndCapsHugeLines(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("a\nb", strings.Repeat("x", maxLineBytes+500))
	if tr.Len() != 3 {
		t.Fatalf("%d lines", tr.Len())
	}
	if got := tr.r.at(2); len(got) > maxLineBytes+4 || !strings.HasSuffix(got, "…") {
		t.Errorf("huge line is %d bytes", len(got))
	}
}

func TestStoredLineDropsPaddingAndMakesControlsVisible(t *testing.T) {
	padded := "\x1b[48;5;236m┃ hi" + strings.Repeat(" ", 40) + "\x1b[0m"
	if got, want := storedLine(padded), "\x1b[48;5;236m┃ hi\x1b[0m"; got != want {
		t.Errorf("padding kept: %q", got)
	}
	if got := storedLine("a\x1b[2Jb"); strings.Contains(got, "\x1b[2J") {
		t.Errorf("cursor control survived: %q", got)
	}
}

func rowsText(rows []string) string { return strings.Join(screenText(rows), "|") }

func TestViewFollowShowsTheTail(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	fill(tr, 10)
	rows, below := tr.View(20, 4)
	if rowsText(rows) != "line 6|line 7|line 8|line 9" || below != 0 {
		t.Errorf("%q below %d", rowsText(rows), below)
	}
	rows, _ = tr.View(20, 30)
	if len(rows) != 10 {
		t.Errorf("a short transcript gives %d rows", len(rows))
	}
}

func TestViewTailIsDrawnAfterTheLastLine(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	fill(tr, 3)
	tr.SetTail([]string{"partial"})
	rows, _ := tr.View(20, 3)
	if rowsText(rows) != "line 1|line 2|partial" {
		t.Errorf("%q", rowsText(rows))
	}
	if tr.SetTail([]string{"partial"}) {
		t.Error("an equal tail was reported as changed")
	}
	tr.Append("done")
	tr.SetTail(nil)
	rows, _ = tr.View(20, 3)
	if rowsText(rows) != "line 1|line 2|done" {
		t.Errorf("%q", rowsText(rows))
	}
}

func TestScrollUpDownAndFollow(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	fill(tr, 20)
	tr.Scroll(-5, 20, 4)
	rows, below := tr.View(20, 4)
	if rowsText(rows) != "line 11|line 12|line 13|line 14" || below != 5 || tr.Following() {
		t.Errorf("%q below %d following %v", rowsText(rows), below, tr.Following())
	}
	tr.Append("new 1", "new 2")
	rows, below = tr.View(20, 4)
	if rowsText(rows) != "line 11|line 12|line 13|line 14" || below != 7 {
		t.Errorf("new output moved the view: %q below %d", rowsText(rows), below)
	}
	tr.Scroll(3, 20, 4)
	rows, _ = tr.View(20, 4)
	if rowsText(rows) != "line 14|line 15|line 16|line 17" {
		t.Errorf("%q", rowsText(rows))
	}
	tr.Scroll(100, 20, 4)
	rows, below = tr.View(20, 4)
	if !tr.Following() || below != 0 || rowsText(rows) != "line 18|line 19|new 1|new 2" {
		t.Errorf("did not follow again: %q below %d", rowsText(rows), below)
	}
}

func TestScrollClampsAtTheTop(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	fill(tr, 10)
	tr.Scroll(-1000, 20, 4)
	rows, below := tr.View(20, 4)
	if rowsText(rows) != "line 0|line 1|line 2|line 3" || below != 6 {
		t.Errorf("%q below %d", rowsText(rows), below)
	}
	tr.ScrollBottom()
	tr.ScrollTop()
	rows, _ = tr.View(20, 4)
	if rowsText(rows) != "line 0|line 1|line 2|line 3" {
		t.Errorf("%q", rowsText(rows))
	}
}

func TestScrollWhenEverythingFitsKeepsFollowing(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	fill(tr, 3)
	tr.Scroll(-5, 20, 10)
	if !tr.Following() {
		t.Error("scrolling a short transcript stopped following")
	}
	tr.ScrollTop()
	tr.View(20, 10)
	if !tr.Following() {
		t.Error("a top that shows the end should follow")
	}
}

func TestViewKeepsPositionWhenOldLinesAreDropped(t *testing.T) {
	tr := NewTranscript(10, 1<<20)
	fill(tr, 10)
	tr.Scroll(-3, 20, 3)
	rows, _ := tr.View(20, 3)
	if rowsText(rows) != "line 4|line 5|line 6" {
		t.Fatalf("%q", rowsText(rows))
	}
	tr.Append("a", "b")
	rows, below := tr.View(20, 3)
	if rowsText(rows) != "line 4|line 5|line 6" || below != 5 {
		t.Errorf("%q below %d", rowsText(rows), below)
	}
	fill(tr, 8)
	rows, _ = tr.View(20, 3)
	if rowsText(rows) != "a|b|line 0" {
		t.Errorf("a dropped top should clamp to the oldest line: %q", rowsText(rows))
	}
}

func TestViewRewrapsLongLines(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("tail1", "abcdefghij0123456789ABCDEFGHIJ", "tail2")
	rows, _ := tr.View(10, 10)
	if got := rowsText(rows); got != "tail1|abcdefghij|0123456789|ABCDEFGHIJ|tail2" {
		t.Errorf("%q", got)
	}
	rows, _ = tr.View(10, 3)
	if got := rowsText(rows); got != "0123456789|ABCDEFGHIJ|tail2" {
		t.Errorf("follow cut a wrapped line wrongly: %q", got)
	}
	tr.Scroll(-4, 10, 3)
	rows, below := tr.View(10, 3)
	if got := rowsText(rows); got != "tail1|abcdefghij|0123456789" || below != 1 {
		t.Errorf("%q below %d", got, below)
	}
	tr.Scroll(1, 10, 3)
	rows, _ = tr.View(10, 3)
	if got := rowsText(rows); got != "abcdefghij|0123456789|ABCDEFGHIJ" {
		t.Errorf("scrolling by one row through a wrapped line: %q", got)
	}
}

func TestViewWideCharactersWrapWithoutSplitting(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("日本語日本語")
	rows, _ := tr.View(5, 10)
	if got := rowsText(rows); got != "日本|語日|本語" {
		t.Errorf("%q", got)
	}
	for _, r := range rows {
		if displayWidth(r) > 5 {
			t.Errorf("row %q is wider than 5", r)
		}
	}
}

func TestResizeKeepsTopLineWhenScrolledAndBottomWhenFollowing(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 6; i++ {
		tr.Append(strings.Repeat(fmt.Sprint(i), 20))
	}
	rows, _ := tr.View(20, 3)
	if got := rowsText(rows); got != strings.Repeat("3", 20)+"|"+strings.Repeat("4", 20)+"|"+strings.Repeat("5", 20) {
		t.Errorf("following at 20: %q", got)
	}
	rows, _ = tr.View(10, 3)
	if got := rowsText(rows); got != "4444444444|5555555555|5555555555" {
		t.Errorf("following keeps the bottom at 10: %q", got)
	}
	tr.Scroll(-2, 20, 3)
	wide, _ := tr.View(20, 3)
	narrow, _ := tr.View(10, 3)
	if screenText(wide)[0][0] != '1' || screenText(narrow)[0][0] != '1' {
		t.Errorf("the top line changed across a resize: %q then %q", wide[0], narrow[0])
	}
}

func TestShadedRowsKeepTheirShadeAfterRewrap(t *testing.T) {
	shade := "\x1b[48;5;236m"
	row := shade + "┃ " + strings.Repeat("w", 30) + strings.Repeat(" ", 20) + "\x1b[0m"
	tr := NewTranscript(10, 1<<20)
	tr.Append(row)
	rows, _ := tr.View(20, 10)
	if len(rows) != 2 {
		t.Fatalf("a padded row wrapped into %d rows, want 2", len(rows))
	}
	for i, r := range rows {
		got := finishRow(r, 20, true)
		if !strings.Contains(got, shade) || !strings.HasSuffix(got, eraseLine+styleReset) && displayWidth(r) < 20 {
			t.Errorf("row %d lost its shade or its fill: %q", i, got)
		}
	}
	wide := finishRow(mustFirst(tr.View(100, 10)), 100, true)
	if !strings.HasSuffix(wide, eraseLine+styleReset) {
		t.Errorf("a wider window does not fill the shade: %q", wide)
	}
}

func mustFirst(rows []string, _ int) string { return rows[0] }

func TestFinishRowNeverBlanksTheLastCell(t *testing.T) {
	full := strings.Repeat("x", 10)
	if got := finishRow(full, 10, true); got != full {
		t.Errorf("full row changed: %q", got)
	}
	if got := finishRow("ab", 10, false); got != "ab"+eraseLine {
		t.Errorf("short row not erased: %q", got)
	}
	if got := finishRow(strings.Repeat("x", 15), 10, false); displayWidth(got) != 10 {
		t.Errorf("wide row not cut: %q", got)
	}
}
