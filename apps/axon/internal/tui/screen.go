package tui

import (
	"bytes"
	"slices"
	"strconv"
	"sync"
)

// Screen draws the fullscreen interface: the transcript viewport above a
// pinned bottom area, or the centered start screen before the first message.
// Setters only record state; Paint draws one frame and writes only the rows
// that changed since the last one. Lines given to Screen may carry SGR
// styling only; any other control character is printed as visible text.
type Screen struct {
	mu   sync.Mutex
	t    *Terminal
	tr   *Transcript
	memo rowMemo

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

	dirty  bool
	prev   []string
	prevW  int
	prevH  int
	cur    [3]int // visible, row, column
	viewW  int
	viewH  int
	viewIW int
	boxY   int
	boxX   int
	boxN   int
	rows   []string
	links  [][]linkSpan
}

// NewScreen returns a screen on the start layout.
func NewScreen(t *Terminal) *Screen {
	return &Screen{t: t, tr: NewTranscript(MaxTranscriptLines, MaxTranscriptBytes), start: true, dirty: true}
}

// Transcript returns the screen's transcript.
func (s *Screen) Transcript() *Transcript { return s.tr }

// Start reports whether the start screen is shown.
func (s *Screen) Start() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.start
}

// SetStart sets the logo and version rows of the start screen, which is shown
// until EndStart.
func (s *Screen) SetStart(header []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.start && slices.Equal(s.header, header) {
		return
	}
	s.header = slices.Clone(header)
	s.dirty = true
}

// EndStart switches to the session layout.
func (s *Screen) EndStart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.start {
		return
	}
	s.start, s.header = false, nil
	s.dirty = true
}

// Commit appends lines to the transcript. Each may contain newlines.
func (s *Screen) Commit(lines ...string) {
	s.commit(0, lines)
}

// CommitUser appends lines to the transcript and marks them as user input.
func (s *Screen) CommitUser(lines ...string) {
	s.commit(metaUser, lines)
}

func (s *Screen) commit(flags uint16, lines []string) {
	if len(lines) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tr.append(flags, lines)
	s.dirty = true
}

// SetUserShade sets the background style for user input in the transcript.
func (s *Screen) SetUserShade(shade string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tr.userShade != shade {
		s.tr.userShade = shade
		s.dirty = true
	}
}

// ToggleDetail switches the transcript between the quiet view and the
// detailed one, which lasts across ResetTranscript, and reports whether the
// detailed view is now shown. A selection is cleared, since the rows under
// it move.
func (s *Screen) ToggleDetail() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tr.SetDetail(!s.tr.Detail())
	s.sel = nil
	s.dirty = true
	return s.tr.Detail()
}

// ResetTranscript drops every line, for a new or another session.
func (s *Screen) ResetTranscript() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tr.Reset()
	s.sel = nil
	s.dirty = true
}

// SetLive sets the unfinished lines shown after the last transcript line.
func (s *Screen) SetLive(lines []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tr.SetTail(lines) {
		s.dirty = true
	}
}

// SetQueue sets the rows above the input box and reports a height change.
func (s *Screen) SetQueue(lines []string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := len(s.queue) != len(lines)
	if !slices.Equal(s.queue, lines) {
		s.queue, s.dirty = slices.Clone(lines), true
	}
	return changed
}

// SetPrompt sets the rows of the input box and the cursor position within
// them, as a row index and a display column.
func (s *Screen) SetPrompt(lines []string, row, col int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Equal(s.box, lines) && s.boxRow == row && s.boxCol == col {
		return
	}
	s.box, s.boxRow, s.boxCol, s.dirty = slices.Clone(lines), row, col, true
}

// SetHint sets the two sides of the row below the box: the model on the
// left and the hints on the right. While the view is
// scrolled up, the right side shows how much newer output there is.
func (s *Screen) SetHint(left, right string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hintLeft != left || s.hintRight != right {
		s.hintLeft, s.hintRight, s.dirty = left, right, true
	}
}

// SetIndicator sets the row above the box that says what a running agent
// does, or "" for none.
func (s *Screen) SetIndicator(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.indicator != line {
		s.indicator, s.dirty = line, true
	}
}

// SetMenu sets the completion menu, a picker, or a question, drawn as a panel
// in shade directly above the input box, or nil to close it. On the session
// screen it takes rows from the transcript view, on the start screen it
// covers the rows above the box.
func (s *Screen) SetMenu(m Panel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m != nil || s.menu != nil {
		s.menu, s.dirty = m, true
	}
}

// SetStrip sets the subagent rows beneath the working indicator, or nil for none. They give way
// to the transcript when the window is short.
func (s *Screen) SetStrip(lines []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.strip, lines) {
		s.strip, s.dirty = slices.Clone(lines), true
	}
}

// StripRoom reports the rows available to the subagent strip.
func (s *Screen) StripRoom() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.start || s.menu != nil {
		return 0
	}
	w, h := s.t.size()
	width := BoxWidth(w, false)
	if len(s.box) == 0 || displayWidth(s.box[0]) != width || !stripWideEnough(width) {
		return 0
	}
	return max(0, stripRoom(w, h, len(s.box), len(s.queue), s.indicator != ""))
}

// SetStatus replaces the screen's status line.
func (s *Screen) SetStatus(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status != line {
		s.status, s.dirty = line, true
	}
}

// ScrollRows scrolls the transcript by n rows, up when n is negative, and
// ScrollPage by a page less one row.
func (s *Screen) ScrollRows(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.start || s.viewH == 0 {
		return
	}
	s.tr.Scroll(n, s.viewIW, s.viewH)
	s.dirty = true
}

// ScrollPage scrolls by dir pages, using one row of overlap on a full page.
func (s *Screen) ScrollPage(dir int) {
	s.mu.Lock()
	h := s.viewH
	s.mu.Unlock()
	s.ScrollRows(dir * max(1, h-1))
}

// ScrollTop moves to the start of the transcript when it is visible.
func (s *Screen) ScrollTop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.start {
		s.tr.ScrollTop()
		s.dirty = true
	}
}

// ScrollBottom moves to the end of the transcript and follows new lines.
func (s *Screen) ScrollBottom() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tr.Following() {
		s.tr.ScrollBottom()
		s.dirty = true
	}
}

// Invalidate makes the next Paint write every row.
func (s *Screen) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.prev, s.dirty = nil, true
}

// Paint draws the frame if anything changed. The rows that differ from the
// last frame are overwritten in place inside one synchronized update, with
// no screen clear.
func (s *Screen) Paint() { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	s.mu.Lock()
	defer s.mu.Unlock()
	w, h := s.t.size()
	if !s.dirty && w == s.prevW && h == s.prevH {
		return
	}
	s.dirty = false
	if s.sel != nil && !s.sel.grid && (s.start || s.sel.w != w-2*Margin(w) || !s.tr.valid(s.sel.lo.seq)) {
		s.sel = nil
	}
	if s.sel != nil && s.sel.grid && (w != s.prevW || h != s.prevH) {
		s.sel = nil
	}
	var sel, grid *selection
	if s.sel != nil && s.sel.shown() {
		if s.sel.grid {
			grid = s.sel
		} else {
			sel = s.sel
		}
	}
	if s.search != nil {
		s.search.sync(s.tr)
	}
	f := composeFrame(frameInput{
		memo: &s.memo,
		w:    w, h: h, tr: s.tr, start: s.start, header: s.header,
		queue: s.queue, box: s.box, boxRow: s.boxRow, boxCol: s.boxCol, boxTop: s.boxTop,
		hintLeft: s.hintLeft, hintRight: s.hintRight, indicator: s.indicator, menu: s.menu, strip: s.strip, status: s.status, search: s.search, sel: sel,
	})
	s.boxTop, s.viewW, s.viewH, s.viewIW, s.links = f.boxTop, w, f.viewH, f.viewW, f.links
	s.boxY, s.boxX, s.boxN, s.rows = f.boxY, f.boxX, f.boxN, f.rows
	if grid != nil {
		f.rows = markGrid(f.rows, grid)
	}
	full := s.prev == nil || w != s.prevW || h != s.prevH
	cur := [3]int{0, f.curRow, f.curCol}
	if f.cursor {
		cur[0] = 1
	}
	changed := full || cur != s.cur
	var b bytes.Buffer
	b.WriteString(syncOn + cursorHide)
	for y, row := range f.rows {
		if !full && row == s.prev[y] {
			continue
		}
		changed = true
		moveTo(&b, y+1, 1)
		b.WriteString(row)
	}
	if !changed {
		return
	}
	if f.cursor {
		moveTo(&b, f.curRow+1, f.curCol+1)
		b.WriteString(cursorShow)
	}
	b.WriteString(syncOff)
	s.t.write(b.Bytes())
	s.prev, s.prevW, s.prevH, s.cur = f.rows, w, h, cur
}

// LinkAt is the address of the hyperlink at the cell in column col and row
// row of the last frame, both counted from 0, or "".
func (s *Screen) LinkAt(col, row int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return linkAt(s.links, col, row)
}

func linkAt(links [][]linkSpan, col, row int) string {
	if row < 0 || row >= len(links) {
		return ""
	}
	for _, sp := range links[row] {
		if col >= sp.start && col < sp.end {
			return sp.url
		}
	}
	return ""
}

func moveTo(b *bytes.Buffer, row, col int) {
	b.WriteString("\x1b[")
	b.WriteString(strconv.Itoa(row))
	b.WriteByte(';')
	b.WriteString(strconv.Itoa(col))
	b.WriteByte('H')
}

// BoxCell is the cell at column col and row row of the last frame as a row
// and column of the input box, counted from its top left corner, and false
// when the cell is not on one of the box's text rows.
func (s *Screen) BoxCell(col, row int) (boxRow, boxCol int, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := row - s.boxY
	if s.boxN == 0 || i < boxLead || i >= s.boxN-boxTrail {
		return 0, 0, false
	}
	return i + s.boxTop, col - s.boxX, true
}

// SelBegin starts a selection at the cell in column col and row row of the
// last frame, dropping the one before it. count is 1 for a press, 2 for a
// double click, which selects the word, and 3 for a triple click, which
// selects the line. A press in the transcript selects its text however it
// is scrolled; a press anywhere else selects the cells of the frame.
func (s *Screen) SelBegin(col, row, count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sel != nil {
		s.sel, s.dirty = nil, true
	}
	mode := min(max(count, 1), lineMode)
	if s.start || s.viewH == 0 || row < 0 || row >= s.viewH {
		s.gridBegin(col, row, mode)
		return
	}
	pos, ok := s.tr.posAt(s.viewIW, s.viewH, col-Margin(s.viewW), row, false)
	if !ok {
		s.gridBegin(col, row, mode)
		return
	}
	sel := &selection{w: s.viewIW, mode: mode}
	sel.a0, sel.a1 = s.tr.unitAt(pos, sel.mode, sel.w)
	sel.c0, sel.c1 = sel.a0, sel.a1
	sel.update()
	s.sel = sel
	if sel.shown() {
		s.dirty = true
	}
}

func (s *Screen) gridBegin(col, row, mode int) {
	if row < 0 || row >= len(s.rows) {
		return
	}
	sel := &selection{grid: true, mode: mode}
	sel.a0, sel.a1 = gridUnit(s.rows, cellPos{seq: row, col: max(0, col)}, mode)
	sel.c0, sel.c1 = sel.a0, sel.a1
	sel.update()
	s.sel = sel
	if sel.shown() {
		s.dirty = true
	}
}

// SelDrag extends the selection to the cell at col and row. A pointer on the
// first row of the transcript scrolls it up by a row, and one below the
// transcript scrolls it down by a row, so that dragging past an edge goes on
// selecting. It reports whether the frame changed.
func (s *Screen) SelDrag(col, row int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.extend(col, row, true)
}

func (s *Screen) extend(col, row int, edge bool) bool {
	sel := s.sel
	if sel != nil && sel.grid {
		return s.gridExtend(col, row)
	}
	if sel == nil || s.start || s.viewH == 0 || sel.w != s.viewIW {
		return false
	}
	changed := false
	if edge && row <= 0 {
		s.tr.Scroll(-1, s.viewIW, s.viewH)
		row, changed = 0, true
	} else if edge && row >= s.viewH {
		s.tr.Scroll(1, s.viewIW, s.viewH)
		row, changed = s.viewH-1, true
	}
	pos, ok := s.tr.posAt(s.viewIW, s.viewH, col-Margin(s.viewW), row, true)
	if !ok {
		return changed
	}
	was := *sel
	sel.c0, sel.c1 = s.tr.unitAt(pos, sel.mode, sel.w)
	if sel.c0 != sel.a0 || sel.c1 != sel.a1 {
		sel.moved = true
	}
	sel.update()
	if changed || *sel != was {
		s.dirty = true
		return true
	}
	return false
}

// SelRelease ends the selection at the cell at col and row. It reports
// whether there is a selection, and its text. A press that did not move
// leaves none, and a selection of blank cells is dropped with empty text.
func (s *Screen) SelRelease(col, row int) (text string, selected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.extend(col, row, false)
	sel := s.sel
	if sel == nil {
		return "", false
	}
	if !sel.shown() {
		s.sel = nil
		return "", false
	}
	if sel.grid {
		text = gridText(s.rows, sel.lo, sel.hi)
	} else {
		text = s.tr.selectedText(sel.lo, sel.hi, sel.w)
	}
	if text == "" {
		s.sel, s.dirty = nil, true
	}
	return text, true
}

// SelClear drops the selection and reports whether there was one shown.
func (s *Screen) SelClear() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sel == nil {
		return false
	}
	shown := s.sel.shown()
	s.sel, s.dirty = nil, true
	return shown
}
