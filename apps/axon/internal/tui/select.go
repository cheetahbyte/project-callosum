package tui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// ContMark in a line says that it continues the line before it: the
	// renderer wrapped one logical line into several. BodyMark ends the
	// decoration at the start of a line, the bullet, gutter, or prompt that
	// the renderer added. Both are SGR sequences with a parameter no
	// terminal acts on, and the transcript removes them when it stores a
	// line.
	ContMark = "\x1b[9901m"
	// BodyMark marks where the renderer's line prefix ends and the text begins.
	BodyMark = "\x1b[9902m"
	// QuietMark keeps a line to the quiet view of the transcript, the
	// default, and DetailMark to the detailed one that Ctrl+O switches to.
	// A line with neither shows in both.
	QuietMark = "\x1b[9903m"
	// DetailMark marks a line shown only in the detail view.
	DetailMark = "\x1b[9904m"

	metaCont     = 1 << 15
	metaUser     = 1 << 14
	metaQuiet    = 1 << 13
	metaDetail   = 1 << 12
	metaLeadMask = metaDetail - 1
	lineEnd      = 1 << 30
	wordMode     = 2
	lineMode     = 3
)

// parseMarks removes ContMark and BodyMark from line and returns what they
// said: the continuation bit and the display width of the decoration.
func parseMarks(line string) (string, uint16) {
	if !strings.Contains(line, "\x1b[990") {
		return line, 0
	}
	var meta uint16
	if strings.Contains(line, ContMark) {
		meta = metaCont
		line = strings.ReplaceAll(line, ContMark, "")
	}
	if strings.Contains(line, QuietMark) {
		meta |= metaQuiet
		line = strings.ReplaceAll(line, QuietMark, "")
	}
	if strings.Contains(line, DetailMark) {
		meta |= metaDetail
		line = strings.ReplaceAll(line, DetailMark, "")
	}
	if i := strings.Index(line, BodyMark); i >= 0 {
		lead := max(0, min(displayWidth(line[:i]), metaLeadMask))
		meta |= uint16(lead & metaLeadMask)
		line = strings.ReplaceAll(line, BodyMark, "")
	}
	return line, meta
}

// MarkContinuations marks every row but the first as a continuation.
func MarkContinuations(rows []string) []string {
	for i := 1; i < len(rows); i++ {
		rows[i] = ContMark + rows[i]
	}
	return rows
}

// cellPos is a cell of the transcript: the row of the line seq, counted
// from the first row of that line cut at the viewport width, and the column.
type cellPos struct{ seq, row, col int }

func (a cellPos) less(b cellPos) bool {
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	if a.row != b.row {
		return a.row < b.row
	}
	return a.col < b.col
}

// cell is one grapheme cluster of a line as drawn: its bytes in the line's
// visible text, and where the line cut at the viewport width puts it.
type cell struct {
	off, end int
	row, col int
	w        int
	s        string
}

func lineCells(line string, width int) []cell {
	var cs []cell
	row, col, off := 0, 0, 0
	scan(line, func(t token) {
		if t.kind == tokEsc {
			return
		}
		if width > 0 && col > 0 && col+t.w > width {
			row++
			col = 0
		}
		cs = append(cs, cell{off, off + len(t.s), row, col, t.w, t.s})
		col += t.w
		off += len(t.s)
	})
	return cs
}

func (c cell) lastCol() int { return c.col + max(c.w, 1) - 1 }

func (c cell) within(seq int, lo, hi cellPos) bool {
	return !(cellPos{seq, c.row, c.lastCol()}).less(lo) && !hi.less(cellPos{seq, c.row, c.col})
}

// selection is a range of the transcript chosen with the mouse. The anchor
// and the current unit are cells, words, or whole lines, and the range runs
// from the earlier start to the later end, both ends included. A grid
// selection is one of the frame's cells outside the transcript instead: seq
// is the frame row and row is always 0.
type selection struct {
	grid   bool
	w      int
	mode   int
	a0, a1 cellPos
	c0, c1 cellPos
	lo, hi cellPos
	moved  bool
}

func (s *selection) update() {
	s.lo, s.hi = s.a0, s.a1
	if s.c0.less(s.lo) {
		s.lo = s.c0
	}
	if s.hi.less(s.c1) {
		s.hi = s.c1
	}
}

func (s *selection) shown() bool { return s.moved || s.mode > 1 }

func wordClass(s string) int {
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case r == ' ':
		return 0
	case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
		return 1
	}
	return 2
}

// unitAt is the first and last cell of what a press at pos selects.
func (t *Transcript) unitAt(pos cellPos, mode, w int) (lo, hi cellPos) {
	if mode < wordMode {
		return pos, pos
	}
	if mode == lineMode {
		first, last := pos.seq, pos.seq
		lo, hi := t.segment(pos.seq)
		for first > lo && t.metaAt(first)&metaCont != 0 {
			first--
		}
		for last+1 < hi && t.metaAt(last+1)&metaCont != 0 {
			last++
		}
		rows := 0
		if cells := lineCells(t.lineAt(last), w); len(cells) > 0 {
			rows = cells[len(cells)-1].row
		}
		return cellPos{first, 0, 0}, cellPos{last, rows, lineEnd}
	}
	cells := lineCells(t.lineAt(pos.seq), w)
	at := -1
	for i, c := range cells {
		if c.row == pos.row && pos.col >= c.col && pos.col <= c.lastCol() {
			at = i
			break
		}
	}
	if at < 0 {
		return pos, pos
	}
	class := wordClass(cells[at].s)
	i, j := at, at
	for i > 0 && wordClass(cells[i-1].s) == class {
		i--
	}
	for j+1 < len(cells) && wordClass(cells[j+1].s) == class {
		j++
	}
	return cellPos{pos.seq, cells[i].row, cells[i].col}, cellPos{pos.seq, cells[j].row, cells[j].lastCol()}
}

type rowRef struct{ seq, sub int }

func (t *Transcript) rowRefs(v viewport, w int) []rowRef {
	refs := make([]rowRef, 0, len(v.rows))
	first := v.topSub
	for seq := v.topSeq; seq <= v.lastSeq && len(refs) < len(v.rows); seq = t.nextShown(seq+1, v.lastSeq+1) {
		n := t.rowCount(seq, w)
		for sub := first; sub < n && len(refs) < len(v.rows); sub++ {
			refs = append(refs, rowRef{seq, sub})
		}
		first = 0
	}
	return refs
}

// posAt is the cell shown at column x and row y of a viewport w cells wide
// and h rows high. A row below the last one drawn is clamped to the end of
// it when clamp is set, and reported as missing otherwise.
func (t *Transcript) posAt(w, h, x, y int, clamp bool) (cellPos, bool) {
	refs := t.rowRefs(t.layout(w, h), w)
	if len(refs) == 0 {
		return cellPos{}, false
	}
	if y < 0 || y >= len(refs) {
		if !clamp {
			return cellPos{}, false
		}
		if y < 0 {
			y, x = 0, 0
		} else {
			y, x = len(refs)-1, lineEnd
		}
	}
	return cellPos{refs[y].seq, refs[y].sub, max(0, x)}, true
}

// selectedText is the text of the cells from lo to hi without styles. A
// logical line is one line of text however it was wrapped, the decoration
// the renderer put before it is left out, and rows of a wrapped line that
// the renderer cut are joined with the space it dropped.
func (t *Transcript) selectedText(lo, hi cellPos, w int) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var out strings.Builder
	prevEmpty := true
	for seq := lo.seq; seq <= hi.seq && seq < t.end(); seq++ {
		if !t.valid(seq) || t.hidden(seq) {
			continue
		}
		meta := t.metaAt(seq)
		lead := int(meta & metaLeadMask)
		var piece strings.Builder
		for _, c := range lineCells(t.lineAt(seq), w) {
			if c.row == 0 && c.col < lead || !c.within(seq, lo, hi) {
				continue
			}
			piece.WriteString(c.s)
		}
		text := strings.TrimRight(piece.String(), " ")
		cont := meta&metaCont != 0 && seq > lo.seq
		if cont {
			text = strings.TrimLeft(text, " ")
		}
		if seq > lo.seq {
			if cont {
				if !prevEmpty && text != "" {
					out.WriteByte(' ')
				}
			} else {
				out.WriteByte('\n')
			}
		}
		out.WriteString(text)
		prevEmpty = text == ""
	}
	return out.String()
}

// selectionSpan is the visible text of the line seq that lo to hi covers, as
// a byte range, and false when it covers none of it.
func (t *Transcript) selectionSpan(seq int, sel *selection, w int) (hlSpan, bool) {
	if seq < sel.lo.seq || seq > sel.hi.seq {
		return hlSpan{}, false
	}
	span, found := hlSpan{}, false
	for _, c := range lineCells(t.lineAt(seq), w) {
		if !c.within(seq, sel.lo, sel.hi) {
			continue
		}
		if !found {
			span.start, found = c.off, true
		}
		span.end = c.end
	}
	return span, found
}

// gridUnit is the first and last cell of what a press at pos of the frame
// rows selects: the cell, the word on it, or the whole row.
func gridUnit(rows []string, pos cellPos, mode int) (lo, hi cellPos) {
	if mode == lineMode {
		return cellPos{seq: pos.seq}, cellPos{seq: pos.seq, col: lineEnd}
	}
	if mode < wordMode || pos.seq < 0 || pos.seq >= len(rows) {
		return pos, pos
	}
	cells := lineCells(strings.TrimSuffix(rows[pos.seq], eraseLine), 0)
	at := -1
	for i, c := range cells {
		if pos.col >= c.col && pos.col <= c.lastCol() {
			at = i
			break
		}
	}
	if at < 0 {
		return pos, pos
	}
	class := wordClass(cells[at].s)
	i, j := at, at
	for i > 0 && wordClass(cells[i-1].s) == class {
		i--
	}
	for j+1 < len(cells) && wordClass(cells[j+1].s) == class {
		j++
	}
	return cellPos{seq: pos.seq, col: cells[i].col}, cellPos{seq: pos.seq, col: cells[j].lastCol()}
}

func (s *Screen) gridExtend(col, row int) bool {
	sel := s.sel
	if len(s.rows) == 0 {
		return false
	}
	row = min(max(row, 0), len(s.rows)-1)
	was := *sel
	sel.c0, sel.c1 = gridUnit(s.rows, cellPos{seq: row, col: max(0, col)}, sel.mode)
	if sel.c0 != sel.a0 || sel.c1 != sel.a1 {
		sel.moved = true
	}
	sel.update()
	if *sel != was {
		s.dirty = true
		return true
	}
	return false
}

// gridBorder is drawn around boxes and panels, and is left out of the
// copied text at either end of a row.
const gridBorder = "│╭╮╰╯├┤─"

// gridText is the text of the frame cells from lo to hi without styles, one
// line per row, each row's border and trailing blanks cut, the blank rows
// at either end dropped, and the indent the rows share removed.
func gridText(rows []string, lo, hi cellPos) string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var lines []string
	for y := max(lo.seq, 0); y <= hi.seq && y < len(rows); y++ {
		var piece strings.Builder
		for _, c := range lineCells(strings.TrimSuffix(rows[y], eraseLine), 0) {
			if c.within(y, lo, hi) {
				piece.WriteString(c.s)
			}
		}
		text := strings.TrimRight(piece.String(), " ")
		if trimmed := strings.Trim(text, gridBorder); trimmed != text {
			text = strings.TrimRight(strings.TrimLeft(trimmed, " "), " ")
		}
		lines = append(lines, text)
	}
	for len(lines) > 0 && lines[0] == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	indent := -1
	for _, l := range lines {
		if l != "" {
			n := len(l) - len(strings.TrimLeft(l, " "))
			if indent < 0 || n < indent {
				indent = n
			}
		}
	}
	for i, l := range lines {
		if l != "" {
			lines[i] = l[indent:]
		}
	}
	return strings.Join(lines, "\n")
}

// markGrid is rows with the cells of the grid selection sel highlighted.
func markGrid(rows []string, sel *selection) []string {
	out := slices.Clone(rows)
	for y := max(sel.lo.seq, 0); y <= sel.hi.seq && y < len(out); y++ {
		span, found := hlSpan{}, false
		row := strings.TrimSuffix(out[y], eraseLine)
		for _, c := range lineCells(row, 0) {
			if !c.within(y, sel.lo, sel.hi) {
				continue
			}
			if !found {
				span.start, found = c.off, true
			}
			span.end = c.end
		}
		if found {
			out[y] = highlightLine(row, []hlSpan{span}) + out[y][len(row):]
		}
	}
	return out
}
