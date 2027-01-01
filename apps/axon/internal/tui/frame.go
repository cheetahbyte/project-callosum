package tui

import (
	"fmt"
	"strings"
)

const (
	startBoxMin   = 72
	startBoxMax   = 110
	startBoxShare = 75
	startNarrow   = 90
	startTextRows = 1
	startBoxRows  = boxLead + startTextRows + boxTrail
	minViewport   = 1
	indicatorRows = 2 // a blank row, then the indicator
	maxQueueRows  = 5
	minMarginCols = 60
	marginCols    = 2
	boxLead       = 1
	boxTrail      = 1
	maxStartNotes = 64
)

// Margin is the empty space on each side of the session screen, none in a
// window narrower than minMarginCols.
func Margin(w int) int {
	if w >= minMarginCols {
		return marginCols
	}
	return 0
}

// StatusSpan is where the status row's text goes: the column it starts at
// and its width. It is the span of the hint row below the input box, in a
// session and on the start screen, so that both rows share their edges.
func StatusSpan(w int, start bool) (lead, width int) {
	bw := BoxWidth(w, start)
	off := Margin(w)
	if start {
		off = (w - bw) / 2
	}
	l, width := hintSpan(bw)
	return off + l, width
}

// BoxWidth is the width of the input box: the window inside its margins in a
// session. On the start screen it is the same in a window narrower than
// startNarrow, but never less than it is at minMarginCols-1, where the margin
// begins, so that it does not shrink as the window grows. From startNarrow on
// it is startBoxShare percent of the window, at least startBoxMin and at most
// startBoxMax cells, and at least as wide as it is just below startNarrow.
func BoxWidth(w int, start bool) int {
	if !start {
		return max(1, w-2*Margin(w))
	}
	narrow := func(w int) int { return min(w, max(BoxWidth(w, false), minMarginCols-1)) }
	if w < startNarrow {
		return max(1, narrow(w))
	}
	return min(startBoxMax, max(w*startBoxShare/100, startBoxMin, narrow(startNarrow-1)))
}

// StartTextWidth is the width of the text below the start screen's box: the
// hint row's column, as wide as that row.
func StartTextWidth(w int) int {
	bw := BoxWidth(w, true)
	lead, width := hintSpan(bw)
	if lead == 0 {
		return bw
	}
	return width
}

// NoticeWidth is the width a notice is wrapped to when it is committed. A
// committed line is not wrapped again, so it must fit both the start screen
// and the session screen.
func NoticeWidth(w int) int {
	return max(1, min(StartTextWidth(w), BoxWidth(w, false)))
}

// WrapNotice wraps text at spaces into rows of at most width cells, with
// continuation rows indented by two.
func WrapNotice(text string, width int) []string {
	return wrapWords(text, width, "", "  ")
}

// WrapRows wraps text at spaces into rows of at most width cells, the first
// row led by first and every later one by cont.
func WrapRows(text string, width int, first, cont string) []string {
	return wrapWords(text, width, first, cont)
}

type startPlan struct {
	top, logo, logoGap, version, boxGap int
}

// planStart places the start screen's group in rows rows: the logo, a
// blank row, the version, two blank rows, the box of box rows, and the hint
// row. When it does not fit, the blank rows around the version go first, then
// the logo, then the version, so the box and the hint row stay. The group is
// placed a little above the middle.
func planStart(rows, box, logo int, version bool) startPlan {
	p := startPlan{logo: logo, logoGap: 1, boxGap: 2}
	if version {
		p.version = 1
	}
	if logo == 0 {
		p.logoGap = 0
	}
	if logo == 0 && !version {
		p.boxGap = 0
	}
	need := func() int {
		return p.logo + p.logoGap + p.version + p.boxGap + box + 1
	}
	if need() > rows {
		p.logoGap, p.boxGap = 0, 0
	}
	if need() > rows {
		p.logo, p.logoGap = 0, 0
	}
	if need() > rows {
		p.version, p.boxGap = 0, 0
	}
	p.top = max(0, (rows-need())*2/5)
	return p
}

// frameInput is everything one frame shows. Rows other than the
// transcript's are rendered by the caller for width w.
// rowMemo keeps the finished transcript rows of the last frame, so a frame
// that only adds a token measures the rows that did not change once. It
// holds at most two frames of rows; a nil memo keeps nothing.
type rowMemo struct {
	w         int
	prev, cur map[string]string
}

func (m *rowMemo) reset(w int) {
	if m == nil {
		return
	}
	if m.w != w {
		m.w, m.prev = w, nil
	}
	m.cur = make(map[string]string, len(m.prev))
}

func (m *rowMemo) finish(row string, compute func() string) string {
	if m == nil {
		return compute()
	}
	out, ok := m.prev[row]
	if !ok {
		out = compute()
	}
	m.cur[row] = out
	return out
}

func (m *rowMemo) rotate() {
	if m != nil {
		m.prev, m.cur = m.cur, nil
	}
}

type frameInput struct {
	memo      *rowMemo
	w, h      int
	tr        *Transcript
	start     bool
	header    []string
	queue     []string
	box       []string
	boxRow    int
	boxCol    int
	boxTop    int
	hintLeft  string
	hintRight string
	indicator string
	menu      Panel
	strip     []string
	status    string
	search    *Search
	sel       *selection
}

type frame struct {
	rows   []string
	cursor bool
	curRow int
	curCol int
	viewH  int
	viewW  int
	boxTop int
	boxY   int
	boxX   int
	boxN   int
	links  [][]linkSpan
}

// boxWindow cuts the box rows to max rows by dropping text rows, keeping
// the padding row above them and the empty, info, and padding rows below.
// The window starts at top, a text row index, unless the cursor row would
// leave it, and the start it used is returned with the cursor's new row.
func boxWindow(box []string, row, maxRows, top int) (rows []string, curRow, newTop int) {
	if len(box) <= maxRows || len(box) <= boxLead+boxTrail+1 {
		return box, row, 0
	}
	text, trailer := box[boxLead:len(box)-boxTrail], box[len(box)-boxTrail:]
	avail := max(1, maxRows-boxLead-boxTrail)
	row = max(0, row-boxLead)
	top = min(max(top, 0), len(text)-avail)
	if row < top {
		top = row
	}
	if row >= top+avail {
		top = row - avail + 1
	}
	top = min(max(top, 0), len(text)-avail)
	rows = append(append(append([]string(nil), box[:boxLead]...), text[top:top+avail]...), trailer...)
	return rows, boxLead + row - top, top
}

// finishRow makes a row end cleanly: cut to the width, then an erase to the
// end of the line when it is shorter. With extend a background still on at
// its end continues to the edge.
func finishRow(row string, w int, extend bool) string {
	width := displayWidth(row)
	if width > w {
		rows, _ := splitRows(row, w)
		row, width = rows[0], w
	}
	if extend {
		if f := fillRow(row, w); f != row {
			return f
		}
	}
	if width >= w {
		return row
	}
	return row + eraseLine
}

func indent(rows []string, n int) []string {
	if n <= 0 {
		return rows
	}
	pad := spaces(n)
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = pad + r
	}
	return out
}

func scrollHint(below int) string {
	noun := "lines"
	if below == 1 {
		noun = "line"
	}
	return StyleAccent + fmt.Sprintf("↓ %d more %s · end to jump", below, noun) + StyleFgOff
}

func composeFrame(in frameInput) frame { //nolint:gocognit // legacy state machine kept intact
	w, h := max(1, in.w), max(1, in.h)
	f := frame{rows: make([]string, 0, h), boxTop: in.boxTop}
	put := func(rows []string, extend bool) {
		for _, r := range rows {
			if len(f.rows) < h {
				f.rows = append(f.rows, finishRow(r, w, extend))
			}
		}
	}
	pad := func(upTo int) {
		for len(f.rows) < min(upTo, h) {
			f.rows = append(f.rows, eraseLine)
		}
	}
	statusLead, _ := StatusSpan(w, in.start)
	status := finishRow(truncate(spaces(statusLead)+in.status, w), w, false)
	last := h - 1

	if in.start {
		in.startFrame(&f, put, pad, last)
	} else {
		m := Margin(w)
		iw := w - 2*m
		boxMax := max(boxLead+boxTrail+2, h/3)
		boxMax = min(boxMax, max(boxLead+boxTrail+1, h-4))
		box, curRow, top := boxWindow(in.box, in.boxRow, boxMax, in.boxTop)
		f.boxTop = top
		// The indicator takes two rows: a blank one keeps it off the transcript.
		ind := 0
		if in.indicator != "" {
			ind = indicatorRows
		}
		room := h - len(box) - 3 - minViewport - ind
		var menu []string
		if in.menu != nil {
			l := newPanelLayout(iw)
			var sep string
			var ok bool
			menu, sep, ok = l.attach(in.menu.RenderMenu(iw, max(0, room-len(l.top()))), panelTitle(in.menu, iw))
			if ok && len(box) > 0 {
				box = append([]string{sep}, box[1:]...)
			}
			room -= len(menu)
		}
		var queue []string
		if in.menu == nil && len(box) > 0 {
			if n := pendingHeight(len(in.queue), room); n > 0 {
				top := boxTop(iw)
				const title = "╭─ Pending messages "
				if fill := iw - displayWidth(title) - 1; fill >= 0 {
					top = borderChar(title + strings.Repeat(borderFill, fill) + "╮")
				}
				queue = append(queue, top)
				for _, line := range in.queue[:n-1] {
					queue = append(queue, boxRow(line, iw, false))
				}
				box = append([]string{boxSeparator(iw)}, box[1:]...)
			}
		}
		var strip []string
		if in.menu == nil && len(in.strip) > 0 && displayWidth(in.strip[0]) == iw && stripFit(len(in.strip), stripRoom(w, h, len(in.box), len(in.queue), ind != 0)) > 0 {
			strip = in.strip
			if ind == 0 {
				ind = indicatorRows
				in.indicator = styleDim + stripTitle + styleReset
			}
		}
		bottom := len(queue) + ind + len(menu) + 1 + len(box) + 1 + len(strip) + 1
		viewH := max(0, h-bottom)
		rows, below := in.view(iw, viewH)
		spacer := ind > 0
		if spacer && below == 0 && len(rows) > 0 && strings.TrimSpace(plainText(rows[len(rows)-1])) == "" {
			// The transcript already ends in a blank row, which keeps the
			// indicator off the text: a second one would show two.
			viewH++
			rows, below = in.view(iw, viewH)
			spacer = false
		}
		in.memo.reset(w)
		lead := spaces(m)
		for _, r := range rows {
			if len(f.rows) < h {
				f.rows = append(f.rows, in.memo.finish(r, func() string {
					if m > 0 {
						r = padRow(r, iw)
					}
					return finishRow(lead+r, w, m == 0)
				}))
			}
		}
		in.memo.rotate()

		right := in.hintRight
		if below > 0 {
			right = scrollHint(below)
		}
		if ind > 0 {
			r := []string{in.indicator}
			if spacer {
				r = append([]string{""}, r...)
			}
			put(indent(r, m), false)
		}
		put(indent(strip, m), false)
		if !spacer && ind > 0 {
			ind--
		}
		pad(viewH + ind + len(strip) + 1)
		put(indent(queue, m), false)
		put(indent(menu, m), false)
		f.curRow, f.curCol = len(f.rows)+curRow, m+in.boxCol
		f.boxY, f.boxX, f.boxN = len(f.rows), m, len(box)
		put(indent(box, m), false)
		put(indent([]string{in.hintRow(iw, right)}, m), false)
		f.viewH, f.viewW = viewH, iw
	}
	pad(last)
	if len(f.rows) < h {
		f.rows = append(f.rows, status)
	} else {
		f.rows[last] = status
	}
	f.links = make([][]linkSpan, len(f.rows))
	for i, r := range f.rows {
		if strings.Contains(r, linkPrefix) {
			f.links[i] = rowLinks(r)
			if strings.Contains(r, callScheme) {
				f.rows[i] = stripCallLinks(r)
			}
		}
	}
	f.cursor = len(in.box) > 0 && f.curRow < last && in.search == nil
	f.curCol = min(f.curCol, w-1)
	return f
}

func pendingHeight(n, room int) int {
	if n == 0 || room < 2 {
		return 0
	}
	return 1 + min(n, maxQueueRows, room-1)
}

// stripRoom is how many rows a strip may take on a window of h rows once the
// box, the queue, and the indicator have theirs and the transcript keeps its
// minimum.
func stripRoom(w, h, boxLen, queueLen int, indicator bool) int {
	if w < 1 || h < 1 {
		return 0
	}
	boxMax := max(boxLead+boxTrail+2, h/3)
	boxMax = min(boxMax, max(boxLead+boxTrail+1, h-4))
	ind := 0
	if indicator {
		ind = indicatorRows
	}
	room := h - min(boxLen, boxMax) - 3 - minViewport - ind
	// A tree without an active run supplies its own heading.
	return room - pendingHeight(queueLen, room) - (indicatorRows - ind)
}

func (in frameInput) startFrame(f *frame, put func([]string, bool), pad func(int), last int) {
	w, h := max(1, in.w), max(1, in.h)
	bw := BoxWidth(w, true)
	left := (w - bw) / 2
	lead, _ := hintSpan(bw)
	text := left + lead
	logo, version := max(0, len(in.header)-1), len(in.header) > 0
	plan := planStart(last, min(len(in.box), startBoxRows), logo, version)
	boxStart := plan.top + plan.logo + plan.logoGap + plan.version + plan.boxGap
	boxMax := min(max(startBoxRows, h/3), max(boxLead+boxTrail+1, last-boxStart-1))
	box, curRow, top := boxWindow(in.box, in.boxRow, boxMax, in.boxTop)
	f.boxTop = top
	gap := func(n int) { pad(len(f.rows) + n) }
	pad(plan.top)
	if plan.logo > 0 {
		put(in.header[:plan.logo], false)
		gap(plan.logoGap)
	}
	if plan.version > 0 {
		put(in.header[len(in.header)-1:], false)
	}
	gap(plan.boxGap)
	if in.menu != nil {
		l := newPanelLayout(bw)
		menu, sep, ok := l.attach(in.menu.RenderMenu(bw, max(0, len(f.rows)-len(l.top()))), panelTitle(in.menu, bw))
		f.rows = f.rows[:len(f.rows)-len(menu)]
		put(indent(menu, left), false)
		if ok && len(box) > 0 {
			box = append([]string{sep}, box[1:]...)
		}
	}
	f.curRow, f.curCol = len(f.rows)+curRow, left+in.boxCol
	f.boxY, f.boxX, f.boxN = len(f.rows), left, len(box)
	put(indent(box, left), false)
	put(indent([]string{in.hintRow(bw, in.hintRight)}, left), false)
	put(indent(in.queue, left), false)
	room := last - len(f.rows)
	if room <= 0 {
		return
	}
	rows, _ := in.tr.View(StartTextWidth(w), maxStartNotes)
	for len(rows) > 0 && displayWidth(rows[0]) == 0 {
		rows = rows[1:]
	}
	if len(rows) == 0 {
		return
	}
	rows = rows[:min(len(rows), room)]
	gap(min(1, room-len(rows)))
	put(indent(rows, text), false)
}
