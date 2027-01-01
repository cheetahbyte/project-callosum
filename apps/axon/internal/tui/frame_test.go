package tui

import (
	"strings"
	"testing"
)

func screenText(rows []string) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.TrimRight(plain(strings.ReplaceAll(r, eraseLine, "")), " ")
	}
	return out
}

func rowIndex(rows []string, text string) int {
	for i, r := range rows {
		if strings.TrimSpace(r) == text {
			return i
		}
	}
	return -1
}

func startInput(w, h int, notes []string) frameInput {
	tr := NewTranscript(100, 1<<20)
	tr.Append(notes...)
	return frameInput{
		w: w, h: h, tr: tr, start: true,
		header: StartHeader(w, "dev", false),
		box:    box(1), boxRow: 1, hintLeft: "HINT", status: "STATUS",
	}
}

func TestStartFrameRhythm(t *testing.T) {
	in := startInput(120, 40, []string{"", "Warning: one", "Warning: two"})
	f := composeFrame(in)
	rows := screenText(f.rows)
	if len(rows) != 40 || rows[39] != spaces(15)+"STATUS" {
		t.Fatalf("frame has %d rows, last %q", len(rows), rows[len(rows)-1])
	}
	version := rowIndex(rows, "dev")
	if version < logoHeight+1 {
		t.Fatalf("version row %d", version)
	}
	if rowIndex(rows, strings.TrimSpace(plain(in.header[2]))) != version-1-logoHeight+2 {
		t.Errorf("logo is not %d rows and a blank above the version", logoHeight)
	}
	top := version + 3
	if got := rows[top]; got != strings.Repeat(" ", 15)+"pad" {
		t.Errorf("box starts at %q, want two blank rows below the version at column 15", got)
	}
	if rows[version+1] != "" || rows[version+2] != "" {
		t.Errorf("rows between version and box: %q", rows[version+1:version+3])
	}
	if got := rows[top+3]; got != strings.Repeat(" ", 15)+"HINT" {
		t.Errorf("hint row %q, want it directly below the box at the text column", got)
	}
	if rows[top+4] != "" {
		t.Errorf("one blank row expected between hint and warnings: %q", rows[top+4])
	}
	if rows[top+5] != strings.Repeat(" ", 15)+"Warning: one" || rows[top+6] != strings.Repeat(" ", 15)+"Warning: two" {
		t.Errorf("warnings: %q", rows[top+5:top+7])
	}
	if f.curRow != top+1 || f.curCol != 15 || !f.cursor {
		t.Errorf("cursor %d,%d visible %v, want %d,15", f.curRow, f.curCol, f.cursor, top+1)
	}
	if first := rowIndex(rows, strings.TrimSpace(plain(in.header[2]))) - 2; first != (39-8-logoHeight)*2/5 {
		t.Errorf("group starts at row %d, want a little above the middle", first)
	}
}

func TestStartFrameTypingKeepsTop(t *testing.T) {
	small := startInput(100, 40, nil)
	big := small
	big.box = box(6)
	if a, b := composeFrame(small), composeFrame(big); a.curRow != b.curRow {
		t.Errorf("a taller box moved its top: cursor row %d to %d", a.curRow, b.curRow)
	}
}

func TestPlanStart(t *testing.T) {
	cases := []struct {
		rows                           int
		logo, logoGap, boxGap, version int
	}{
		{44, 3, 1, 2, 1},
		{11, 3, 1, 2, 1},
		{10, 3, 0, 0, 1},
		{8, 3, 0, 0, 1},
		{7, 0, 0, 0, 1},
		{5, 0, 0, 0, 1},
		{4, 0, 0, 0, 0},
		{3, 0, 0, 0, 0},
	}
	for _, c := range cases {
		p := planStart(c.rows, 3, 3, true)
		got := [5]int{p.logo, p.logoGap, p.boxGap, p.version}
		want := [5]int{c.logo, c.logoGap, c.boxGap, c.version}
		if got != want {
			t.Errorf("rows %d: got %+v, want %+v", c.rows, got, want)
		}
		used := p.logo + p.logoGap + p.version + p.boxGap + 3 + 1
		if c.rows >= 4 && (p.top < 0 || p.top+used > c.rows) {
			t.Errorf("rows %d: group of %d rows at %d does not fit", c.rows, used, p.top)
		}
		if free := c.rows - used; free > 0 && p.top != free*2/5 {
			t.Errorf("rows %d: top %d, want %d", c.rows, p.top, free*2/5)
		}
	}
	if p := planStart(30, 3, 0, true); p.logo != 0 || p.logoGap != 0 || p.boxGap != 2 {
		t.Errorf("version only: %+v", p)
	}
	if p := planStart(30, 3, 0, false); p.boxGap != 0 || p.version != 0 {
		t.Errorf("no header: %+v", p)
	}
}

func TestStartFrameDegradesOnShortWindows(t *testing.T) {
	cases := []struct {
		h                     int
		logo, version, boxGap bool
	}{
		{45, true, true, true},
		{15, true, true, true},
		{14, true, true, false},
		{12, true, true, false},
		{11, false, true, false},
		{6, false, true, false},
		{5, false, false, false},
	}
	for _, c := range cases {
		in := startInput(100, c.h, []string{"", "Warning: w"})
		f := composeFrame(in)
		rows := screenText(f.rows)
		if len(rows) != c.h || rows[c.h-1] != "       STATUS" {
			t.Fatalf("height %d: %d rows, last %q", c.h, len(rows), rows[len(rows)-1])
		}
		top := rowIndex(rows, "pad")
		if top < 0 || strings.TrimSpace(rows[top+3]) != "HINT" {
			t.Errorf("height %d: box and hint row missing: %q", c.h, rows)
			continue
		}
		if got := rowIndex(rows, strings.TrimSpace(plain(in.header[2]))) >= 0; got != c.logo {
			t.Errorf("height %d: logo shown %v", c.h, got)
		}
		version := rowIndex(rows, "dev")
		if (version >= 0) != c.version {
			t.Errorf("height %d: version row %d", c.h, version)
		}
		if c.version && (top-version-1 == 2) != c.boxGap {
			t.Errorf("height %d: %d rows between version and box", c.h, top-version-1)
		}
		if f.curRow != top+1 || !f.cursor {
			t.Errorf("height %d: cursor row %d, box at %d", c.h, f.curRow, top)
		}
	}
}

func TestStartFrameWarningsGiveUpBlankRowFirst(t *testing.T) {
	notes := []string{"", "Warning: a", "Warning: b", "Warning: c"}
	roomy := screenText(composeFrame(startInput(100, 24, notes)).rows)
	hint := rowIndex(roomy, "HINT")
	if roomy[hint+1] != "" || rowIndex(roomy, "Warning: a") != hint+2 || rowIndex(roomy, "Warning: c") != hint+4 {
		t.Errorf("warnings must be consecutive after one blank row: %q", roomy[hint:hint+6])
	}
	tight := screenText(composeFrame(startInput(100, 10, notes)).rows)
	hint = rowIndex(tight, "HINT")
	if strings.TrimSpace(tight[hint+1]) != "Warning: a" {
		t.Errorf("a single spare row should show a warning, not a blank: %q", tight[hint:])
	}
}

func TestStartFrameNarrowUsesFullWidth(t *testing.T) {
	in := startInput(50, 20, nil)
	f := composeFrame(in)
	rows := screenText(f.rows)
	if i := rowIndex(rows, "pad"); i < 0 || rows[i] != "pad" {
		t.Errorf("box indented on a narrow window: %q", rows)
	}
	if len(f.rows) != 20 {
		t.Errorf("rows %d", len(f.rows))
	}
}

func TestStartFrameShowsNoticesBelowHint(t *testing.T) {
	f := composeFrame(startInput(100, 30, []string{"Warning: something"}))
	if rowIndex(screenText(f.rows), "Warning: something") < 0 {
		t.Error("the warning is not on the start screen")
	}
}

func box(n int) []string {
	rows := make([]string, n+2)
	rows[0], rows[n+1] = "pad", "pad"
	for i := 0; i < n; i++ {
		rows[i+1] = "T" + string(rune('a'+i))
	}
	return rows
}

func TestSessionFrameLayout(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 50; i++ {
		tr.Append("line " + string(rune('A'+i%26)))
	}
	f := composeFrame(frameInput{w: 80, h: 20, tr: tr, box: box(1), boxRow: 1, hintLeft: "left", hintRight: "right", status: "STATUS"})
	rows := screenText(f.rows)
	if len(rows) != 20 {
		t.Fatalf("%d rows", len(rows))
	}
	if f.viewH != 20-1-3-1-1 {
		t.Fatalf("viewport %d rows, want 14", f.viewH)
	}
	if rows[f.viewH] != "" {
		t.Errorf("no blank row between transcript and box: %q", rows[f.viewH])
	}
	if rows[f.viewH-1] != "  line X" && !strings.HasPrefix(rows[f.viewH-1], "  line") {
		t.Errorf("last viewport row %q", rows[f.viewH-1])
	}
	if rows[f.viewH+1] != "  pad" || rows[f.viewH+3] != "  pad" {
		t.Errorf("box rows %q", rows[f.viewH+1:f.viewH+4])
	}
	if !strings.HasPrefix(rows[f.viewH+4], "  left") || !strings.HasSuffix(rows[f.viewH+4], "right") {
		t.Errorf("hint row %q", rows[f.viewH+4])
	}
	if rows[19] != "  STATUS" {
		t.Errorf("status %q", rows[19])
	}
	if rows[f.curRow] != "  Ta" || f.curCol != 2 {
		t.Errorf("cursor row %d shows %q at column %d", f.curRow, rows[f.curRow], f.curCol)
	}
}

func TestSessionFrameBoxCapAndScroll(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("x")
	in := frameInput{w: 80, h: 30, tr: tr, box: box(20), boxRow: 20, boxCol: 5, hintLeft: "l", status: "S"}
	f := composeFrame(in)
	rows := screenText(f.rows)
	boxRows := 0
	for _, r := range rows {
		if t := strings.TrimSpace(r); strings.HasPrefix(t, "T") || t == "blank" || t == "info" || t == "pad" {
			boxRows++
		}
	}
	if boxRows != 10 {
		t.Errorf("box shows %d rows, want a third of 30", boxRows)
	}
	if strings.TrimSpace(rows[f.curRow]) != "Tt" {
		t.Errorf("cursor row shows %q, want the last text row", rows[f.curRow])
	}
	if f.curCol != 7 {
		t.Errorf("cursor column %d, want 5 plus the margin", f.curCol)
	}
	if first := strings.TrimSpace(rows[f.curRow+1]); first != "pad" {
		t.Errorf("bottom edge missing: %q", rows[f.curRow:f.curRow+3])
	}
	in.boxRow, in.boxTop = 3, f.boxTop
	g := composeFrame(in)
	if r := strings.TrimSpace(screenText(g.rows)[g.curRow]); r != "Tc" {
		t.Errorf("cursor moved up shows %q", r)
	}
	if g.boxTop != 2 {
		t.Errorf("window top %d, want 2", g.boxTop)
	}
}

func TestSessionFrameMargins(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, c := range []struct{ w, margin int }{{100, 2}, {60, 2}, {59, 0}, {30, 0}} {
		tr := NewTranscript(100, 1<<20)
		tr.Append("text", strings.Repeat("y", 200))
		in := frameInput{
			w: c.w, h: 24, tr: tr, box: box(1), boxRow: 1, hintLeft: "left",
			queue: []string{"queued"}, status: "S",
		}
		f := composeFrame(in)
		rows := screenText(f.rows)
		pad := strings.Repeat(" ", c.margin)
		for _, want := range []string{"text", "pad"} {
			if i := rowIndex(rows, want); i < 0 || rows[i] != pad+want {
				t.Errorf("width %d: %q at %q, want margin %d", c.w, want, rows[max(i, 0)], c.margin)
			}
		}
		if f.viewW != c.w-2*c.margin {
			t.Errorf("width %d: view width %d", c.w, f.viewW)
		}
		for _, r := range f.rows {
			if displayWidth(strings.ReplaceAll(r, eraseLine, "")) > c.w {
				t.Errorf("width %d: row too wide %q", c.w, r)
			}
		}
		for _, r := range rows[:f.viewH] {
			if displayWidth(r) > c.w-c.margin {
				t.Errorf("width %d: transcript row touches the right margin: %q", c.w, r)
			}
		}
		q := f.boxY - 1
		if !strings.HasPrefix(rows[q], pad+"│") || !strings.Contains(rows[q], "queued") || !strings.Contains(rows[q-1], "Pending messages") || rows[q-2] != "" {
			t.Errorf("width %d: pending panel %q", c.w, rows[q-2:q+1])
		}
	}
}

func TestSessionFrameUserBlockStopsAtMargin(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append(UserBlock("hi", 96, testShade)...)
	f := composeFrame(frameInput{w: 100, h: 14, tr: tr, box: box(1), boxRow: 1, status: "S"})
	found := 0
	for _, r := range f.rows {
		if !strings.Contains(r, testShade) {
			continue
		}
		if !strings.HasSuffix(r, styleReset+eraseLine) || displayWidth(strings.ReplaceAll(r, eraseLine, "")) != 98 || !strings.HasPrefix(r, "  "+testShade) {
			continue
		}
		found++
	}
	if found != 1 {
		t.Errorf("%d user block rows span margin to margin, want 1", found)
	}
}

func TestSessionFrameRecolorsExistingUserBlocks(t *testing.T) {
	s := NewScreen(nil)
	s.CommitUser(UserBlockRefs("initial prompt", []string{"image chip"}, 80, "", nil)...)
	s.Commit(testShade + "unrelated background" + styleReset)
	search := newSearch()
	search.setQuery("initial", s.tr)
	const light = "\x1b[48;2;238;238;238m"
	const dark = "\x1b[48;2;52;52;52m"
	before, size := s.tr.lineAt(0), s.tr.Bytes()
	for _, shade := range []string{"", light, dark} {
		s.SetUserShade(shade)
		rows, _ := s.tr.markedView(20, 10, search, nil)
		for _, row := range rows[:2] {
			if strings.Contains(row, light) != (shade == light) || strings.Contains(row, dark) != (shade == dark) {
				t.Errorf("shade %q: user row has wrong color: %q", shade, row)
			}
		}
		if !strings.Contains(rows[2], testShade) || s.tr.lineAt(0) != before || s.tr.Bytes() != size {
			t.Fatal("theme change modified unrelated styles or stored lines")
		}
	}
}

func TestHintAndStatusRowsShareLeftAndRightColumns(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, start := range []bool{true, false} {
		for _, w := range []int{50, 80, 120} {
			_, sw := StatusSpan(w, start)
			in := frameInput{w: w, h: 30, tr: NewTranscript(10, 1<<10), start: start, box: box(1), boxRow: 1, hintLeft: "HINT", hintRight: "RIGHT"}
			if start {
				in.header = StartHeader(w, "dev", false)
			}
			in.status = StatusLine(footerSegs(), sw)
			rows := screenText(composeFrame(in).rows)
			hint := -1
			for i, r := range rows {
				if strings.Contains(r, "HINT") {
					hint = i
				}
			}
			if hint < 0 {
				t.Fatalf("width %d start %v: no hint row", w, start)
			}
			status := rows[len(rows)-1]
			bw := BoxWidth(w, start)
			off := Margin(w)
			if start {
				off = (w - bw) / 2
			}
			if got := strings.Index(rows[hint], "HINT"); got != off {
				t.Errorf("width %d start %v: hint row starts at %d, box left border column %d", w, start, got, off)
			}
			if got := len(status) - len(strings.TrimLeft(status, " ")); got != off {
				t.Errorf("width %d start %v: status row starts at %d, box left border column %d: %q", w, start, got, off, status)
			}
			if displayWidth(status) != displayWidth(rows[hint]) {
				t.Errorf("width %d start %v: status row ends at %d, hint row at %d", w, start, displayWidth(status), displayWidth(rows[hint]))
			}
			if want := off + bw; displayWidth(status) != want {
				t.Errorf("width %d start %v: status row ends at %d, box right border column %d", w, start, displayWidth(status), want)
			}
		}
	}
}

func TestMarginAndInnerWidth(t *testing.T) {
	for _, c := range []struct{ w, margin int }{{200, 2}, {60, 2}, {59, 0}, {1, 0}} {
		if Margin(c.w) != c.margin {
			t.Errorf("Margin(%d) = %d, want %d", c.w, Margin(c.w), c.margin)
		}
		if got := BoxWidth(c.w, false); got != max(1, c.w-2*c.margin) {
			t.Errorf("BoxWidth(%d) = %d", c.w, got)
		}
	}
	for _, c := range []struct{ w, want int }{
		{20, 20}, {50, 50}, {59, 59}, {60, 59}, {80, 76}, {89, 85}, {90, 85}, {93, 85}, {113, 85}, {120, 90}, {165, 110}, {220, 110}, {500, 110},
	} {
		if got := BoxWidth(c.w, true); got != c.want {
			t.Errorf("BoxWidth(%d, start) = %d, want %d", c.w, got, c.want)
		}
	}
}

func TestStartBoxWidthIsMonotonicAndLinesUpBelowNarrow(t *testing.T) {
	prev := 0
	for w := 20; w <= 240; w++ {
		bw := BoxWidth(w, true)
		if bw < prev || bw > w {
			t.Errorf("width %d: box %d after %d", w, bw, prev)
		}
		prev = bw
		if w >= 63 && w < startNarrow && bw != BoxWidth(w, false) {
			t.Errorf("width %d: start box %d, session box %d", w, bw, BoxWidth(w, false))
		}
		if w >= startNarrow && (bw < min(startBoxMax, startBoxMin) || bw > startBoxMax) {
			t.Errorf("width %d: box %d out of range", w, bw)
		}
	}
}

func TestStartFramePanelAndHintRowAlignWithBox(t *testing.T) {
	for _, w := range []int{60, 80, 89, 90, 93, 120, 165, 220} {
		bw := BoxWidth(w, true)
		left := (w - bw) / 2
		in := startInput(w, 40, nil)
		in.hintRight = "RIGHT"
		in.menu = bigMenu(3)
		rows := screenText(composeFrame(in).rows)
		hint := -1
		for i, r := range rows {
			if strings.Contains(r, "HINT") {
				hint = i
			}
		}
		if hint < 0 {
			t.Fatalf("width %d: no hint row", w)
		}
		if want := left + bw; displayWidth(rows[hint]) != want || !strings.HasSuffix(rows[hint], "RIGHT") {
			t.Errorf("width %d: hint row %q is %d cells, want it to end at %d", w, rows[hint], displayWidth(rows[hint]), want)
		}
		panel := plain(strings.ReplaceAll(composeFrame(in).rows[hint-startBoxRows-1], eraseLine, ""))
		if displayWidth(panel) != left+bw || !strings.HasPrefix(panel, spaces(left)+"│") {
			t.Errorf("width %d: panel row %q does not span the box (left %d, width %d)", w, panel, left, bw)
		}
	}
}

func TestStartFrameEmptyBoxIsThreeRows(t *testing.T) {
	e := NewEditor(nil)
	lines, _, _ := e.RenderBox(BoxWidth(93, true), startTextRows)
	if len(lines) != 3 || startBoxRows != 3 {
		t.Errorf("empty start box is %d rows, want 3", len(lines))
	}
	if sess, _, _ := e.RenderBox(BoxWidth(93, false), 1); len(sess) != len(lines) {
		t.Errorf("session box %d rows, start box %d", len(sess), len(lines))
	}
}

func TestWrapNotice(t *testing.T) {
	text := `Warning: agent "Explore": model "openai/gpt-6-luna" is not configured; using chatgpt/gpt-6.1-sol`
	got := WrapNotice(text, 40)
	want := []string{`Warning: agent "Explore": model`, `  "openai/gpt-6-luna" is not configured;`, `  using chatgpt/gpt-6.1-sol`}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
	long := WrapNotice("Warning: "+strings.Repeat("x", 50), 20)
	for _, r := range long {
		if displayWidth(r) > 20 {
			t.Errorf("row %q is wider than 20", r)
		}
	}
	if NoticeWidth(150) != 110 || NoticeWidth(60) != 56 || NoticeWidth(40) != 40 {
		t.Errorf("NoticeWidth: %d %d %d", NoticeWidth(150), NoticeWidth(60), NoticeWidth(40))
	}
}

func TestSessionFrameScrollIndicator(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 60; i++ {
		tr.Append("l")
	}
	in := frameInput{w: 80, h: 20, tr: tr, box: box(1), boxRow: 1, hintLeft: "left", hintRight: "right", status: "S"}
	f := composeFrame(in)
	if hint := screenText(f.rows)[f.viewH+1+3]; !strings.Contains(hint, "right") {
		t.Errorf("hint %q", hint)
	}
	tr.Scroll(-10, 80, f.viewH)
	g := composeFrame(in)
	if hint := screenText(g.rows)[g.viewH+1+3]; !strings.Contains(hint, "↓ 10 more lines") {
		t.Errorf("hint %q", hint)
	}
}

func TestFrameRowsNeverExceedWidth(t *testing.T) {
	for _, w := range []int{30, 59, 60, 100} {
		for _, start := range []bool{false, true} {
			tr := NewTranscript(100, 1<<20)
			tr.Append(strings.Repeat("日本", 80), UserBlock(strings.Repeat("語", 80), max(1, w-4), testShade)[1])
			in := frameInput{
				w: w, h: 14, tr: tr, start: start, header: StartHeader(w, "dev", false),
				queue: []string{strings.Repeat("q", 200)},
				box:   []string{strings.Repeat("x", 200), "b", "c", "d", "e"}, boxRow: 1,
				hintLeft: strings.Repeat("h", 200), status: strings.Repeat("s", 200),
			}
			for _, r := range composeFrame(in).rows {
				if displayWidth(strings.ReplaceAll(r, eraseLine, "")) > w {
					t.Errorf("width %d start %v: row %q is %d cells", w, start, r, displayWidth(r))
				}
			}
		}
	}
}

func TestBoxWindowKeepsCursorVisible(t *testing.T) {
	b := box(10)
	for _, c := range []struct{ row, top, wantTop int }{
		{1, 0, 0}, {10, 0, 4}, {4, 6, 3}, {8, 6, 4}, {10, 99, 4},
	} {
		rows, cur, top := boxWindow(b, c.row, 8, c.top)
		if len(rows) != 8 || top != c.wantTop || rows[cur] != b[c.row] {
			t.Errorf("row %d top %d: top %d, cursor on %q", c.row, c.top, top, rows[cur])
		}
		if rows[0] != "pad" || rows[7] != "pad" {
			t.Errorf("the edge rows are missing: %q", rows)
		}
	}
	if rows, cur, top := boxWindow(box(1), 1, 20, 3); len(rows) != 3 || cur != 1 || top != 0 {
		t.Errorf("a box that fits was cut: %q %d %d", rows, cur, top)
	}
}

func TestIndicatorFollowsReplyBeforePendingPanel(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 30; i++ {
		tr.Append("line")
	}
	in := frameInput{w: 80, h: 24, tr: tr, box: box(1), boxRow: 1, queue: []string{"queued"}, indicator: "WORKING", status: "S"}
	f := composeFrame(in)
	rows := screenText(f.rows)
	q, ind, ta := f.boxY-1, rowIndex(rows, "WORKING"), rowIndex(rows, "Ta")
	if ind < 2 || strings.TrimSpace(rows[ind-1]) != "" || strings.TrimSpace(rows[ind-2]) != "line" || q != ind+3 || !strings.Contains(rows[q], "queued") || ta != q+2 {
		t.Errorf("queue %d, indicator %d, box text %d in %q", q, ind, ta, rows)
	}
	idle := composeFrame(frameInput{w: 80, h: 24, tr: tr, box: box(1), boxRow: 1, queue: []string{"queued"}, status: "S"})
	if idle.viewH != f.viewH+indicatorRows || idle.curRow != f.curRow {
		t.Errorf("the indicator and the blank row above it take two transcript rows and leave the box where it is: view %d -> %d, cursor %d -> %d", idle.viewH, f.viewH, idle.curRow, f.curRow)
	}
}

func TestAnIndicatorChangeRewritesOneRow(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 30; i++ {
		tr.Append("line")
	}
	in := frameInput{w: 80, h: 24, tr: tr, box: box(1), boxRow: 1, indicator: "✻ Thinking… (1s)", status: "S"}
	a := composeFrame(in)
	in.indicator = "✽ Thinking… (1s)"
	b := composeFrame(in)
	changed := 0
	for i := range a.rows {
		if a.rows[i] != b.rows[i] {
			changed++
		}
	}
	if changed != 1 || len(a.rows) != len(b.rows) {
		t.Errorf("%d rows changed, want 1", changed)
	}
}

func TestIndicatorNeverExceedsWidth(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("line")
	for w := 20; w <= 200; w++ {
		in := frameInput{w: w, h: 20, tr: tr, box: box(1), boxRow: 1, indicator: strings.Repeat("日本語", 40), menu: bigMenu(3), status: "S"}
		for _, r := range composeFrame(in).rows {
			if got := displayWidth(strings.ReplaceAll(r, eraseLine, "")); got > w {
				t.Fatalf("width %d: row of %d cells %q", w, got, r)
			}
		}
	}
}

func TestIndicatorSharesTheTranscriptsTrailingBlankRow(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("you asked")
	tr.Append("")
	in := frameInput{w: 80, h: 24, tr: tr, box: box(1), boxRow: 1, indicator: "WORKING", status: "S"}
	f := composeFrame(in)
	rows := screenText(f.rows)
	ind := rowIndex(rows, "WORKING")
	if ind < 2 || strings.TrimSpace(rows[ind-1]) != "" || strings.TrimSpace(rows[ind-2]) != "you asked" {
		t.Fatalf("want one blank row between the text and the indicator, got indicator %d in %q", ind, rows)
	}
	idle := composeFrame(frameInput{w: 80, h: 24, tr: tr, box: box(1), boxRow: 1, status: "S"})
	if idle.curRow != f.curRow {
		t.Errorf("the box moved: cursor %d -> %d", idle.curRow, f.curRow)
	}
}
