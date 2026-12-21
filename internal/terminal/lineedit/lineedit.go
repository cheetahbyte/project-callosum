// Package lineedit is a line editor without I/O for a terminal in raw mode.
package lineedit

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Editor is a line editor without I/O: feed it the bytes a terminal in
// raw mode sends and it returns what the user asked for.
type Editor struct {
	buf    []rune
	cursor int
	size   int // of buf in UTF-8 bytes
	events []Event
	// truncated is set once input was dropped in the current Feed call;
	// the rest of that call's text is dropped too, so no text is garbled.
	truncated   bool
	axonKeys    bool
	canComplete func(string) bool

	// Parser state, kept across Feed calls.
	state state
	seq   []byte // parameter and intermediate bytes of a CSI sequence
	utf   []byte // start of a UTF-8 character
	// afterCR is set after a CR, so the LF of CR LF is skipped.
	afterCR bool
	// escEnded is set when an ESC was the last byte of the previous call.
	escEnded bool
	// paste is set between the bracketed paste markers.
	paste bool

	history []string
	// recalled is the history entry being browsed; len(history) is the
	// draft, which keeps the unsent buffer while browsing.
	recalled int
	draft    string
}

type state int

const (
	ground state = iota
	escape       // after ESC
	csi          // after ESC [
	ss3          // after ESC O
	str          // in an OSC, DCS, APC, PM or SOS string, until BEL or ESC
)

// maxSeq bounds the stored bytes of a CSI sequence; longer ones are
// still consumed whole but never recognized.
const maxSeq = 16

// New returns an empty editor.
func New() *Editor { return &Editor{} }

// EnableAxonKeys enables Alt-Backspace word deletion and Ctrl-K joining
// lines at the end of a line. By default the existing key behavior is kept.
func (e *Editor) EnableAxonKeys() { e.axonKeys = true }

// SetCompletion enables completion keys for drafts accepted by match.
func (e *Editor) SetCompletion(match func(string) bool) { e.canComplete = match }

// Kind says what the user asked for.
type Kind int

// The kinds of events Feed returns.
const (
	Submit    Kind = iota // Enter: Text is the message; the buffer is now empty
	Interrupt             // Ctrl-C (0x03); the buffer is unchanged
	EOF                   // Ctrl-D on an empty buffer
	Truncated             // input beyond Limit was dropped; reported, never silent
	Complete
	CompletionUp
	CompletionDown
	Search
	Dismiss
)

// Event is one request from the user.
type Event struct {
	Kind Kind
	Text string
}

// Limit is the largest buffer in bytes.
const Limit = 256 << 10

// Feed consumes input; sequences and characters may be split across calls.
func (e *Editor) Feed(input []byte) []Event {
	e.events, e.truncated = nil, false
	if !e.paste {
		e.afterCR = false
	}
	e.escEnded = e.state == escape
	for i, b := range input {
		// Only a line end that is the last input of the call is Enter;
		// CR LF counts as one line end.
		last := i == len(input)-1 || (b == '\r' && i == len(input)-2 && input[i+1] == '\n')
		e.step(b, last)
	}
	return e.events
}

// step handles one input byte; last says whether it ends the call's input.
func (e *Editor) step(b byte, last bool) {
	switch e.state {
	case escape:
		e.stepEscape(b)
	case csi:
		e.stepCSI(b, last)
	case ss3:
		e.state = ground
		if b >= 0x40 && b <= 0x7e {
			e.ss3Key(b)
		} else {
			e.stepGround(b, last)
		}
	case str:
		e.stepString(b, last)
	default:
		e.stepGround(b, last)
	}
}

// stepString consumes the text of an OSC, DCS, APC, PM or SOS string.
func (e *Editor) stepString(b byte, last bool) {
	switch {
	case b == 0x07:
		e.state = ground
	case b == 0x1b:
		// Either the string terminator ESC \, dropped as an unknown
		// Alt key, or the start of the next sequence.
		e.state = escape
	case b < 0x20 || b == 0x7f:
		// Strings hold no other controls: this is a key, so act on it.
		e.state = ground
		e.stepGround(b, last)
	}
}

func (e *Editor) stepGround(b byte, last bool) {
	if len(e.utf) > 0 || b >= utf8.RuneSelf {
		e.stepUTF8(b, last)
		return
	}
	afterCR := e.afterCR
	e.afterCR = b == '\r'
	switch {
	case b == '\n' && afterCR:
		// The LF of CR LF, already handled with the CR.
	case b == '\r' || b == '\n':
		if last && !e.paste {
			e.enter()
		} else {
			e.insert('\n')
		}
	case b == 0x1b:
		e.state = escape
		e.afterCR = false
	case b == '\t' && e.completion(Complete):
	case b == '\t' || b >= 0x20 && b < 0x7f:
		e.insert(rune(b))
	case !e.paste:
		e.control(b)
	}
}

// stepUTF8 collects the bytes of a multi-byte character and inserts it
// once complete; invalid bytes are dropped.
func (e *Editor) stepUTF8(b byte, last bool) {
	e.utf = append(e.utf, b)
	if !utf8.FullRune(e.utf) {
		return
	}
	r, size := utf8.DecodeRune(e.utf)
	if r == utf8.RuneError && size == 1 {
		// Drop the invalid first byte and read the rest again.
		rest := slices.Clone(e.utf[1:])
		e.utf = e.utf[:0]
		for i, c := range rest {
			e.stepGround(c, last && i == len(rest)-1)
		}
		return
	}
	e.utf = e.utf[:0]
	if !unicode.IsControl(r) {
		e.insert(r)
	}
}

// control handles a control character other than line ends and tab;
// unknown ones are dropped.
func (e *Editor) control(b byte) {
	if e.axonKeys {
		switch b {
		case 0x1f, 0x12: // Ctrl-/ or Ctrl-R
			e.events = append(e.events, Event{Kind: Search})
			return
		case 0x07:
			e.events = append(e.events, Event{Kind: Dismiss})
			return
		}
	}
	switch b {
	case 0x01:
		e.cursor = e.lineStart()
	case 0x02:
		e.left()
	case 0x05:
		e.cursor = e.lineEnd()
	case 0x06:
		e.right()
	case 0x0b:
		end := e.lineEnd()
		if e.axonKeys && end == e.cursor && end < len(e.buf) {
			end++
		}
		e.delete(e.cursor, end)
	case 0x0e:
		e.lineOrHistoryDown()
	case 0x10:
		e.lineOrHistoryUp()
	case 0x15:
		start := e.lineStart()
		e.delete(start, e.cursor)
	case 0x17:
		e.delete(e.wordStart(unicode.IsSpace), e.cursor)
	case 0x03:
		e.events = append(e.events, Event{Kind: Interrupt})
	case 0x08, 0x7f:
		e.backspace()
	case 0x04:
		if len(e.buf) == 0 {
			e.events = append(e.events, Event{Kind: EOF})
		} else {
			e.deleteForward()
		}
	}
}

// stepEscape handles the byte after ESC.
func (e *Editor) stepEscape(b byte) {
	escEnded := e.escEnded
	e.escEnded = false
	e.state = ground
	switch {
	case b == '[':
		e.state, e.seq = csi, e.seq[:0]
	case b == 'O':
		e.state = ss3
	case b == '\r' || b == '\n':
		// Alt+Enter; also when split, so it never submits by accident.
		e.insert('\n')
	case escEnded:
		// The ESC ended the previous call: it was a lone ESC.
		e.stepGround(b, false)
	case b == ']' || b == 'P' || b == '_' || b == '^' || b == 'X':
		e.state = str
	case b == 0x1b:
		// A lone ESC, followed by the start of another sequence.
		e.state = escape
	case (b == 0x7f || b == 0x08) && !e.paste && e.axonKeys:
		e.delete(e.wordStart(notWord), e.cursor)
	case b < 0x20 || b >= 0x7f:
		// A lone ESC before a key or character of its own.
		e.stepGround(b, false)
	case !e.paste:
		e.altKey(b)
	}
}

// altKey handles ESC followed by a printable ASCII byte; unknown ones
// are dropped.
func (e *Editor) altKey(b byte) {
	switch b {
	case 'b':
		e.cursor = e.wordStart(notWord)
	case 'f':
		e.cursor = e.wordEnd()
	case 'd':
		e.delete(e.cursor, e.wordEnd())
	}
}

func (e *Editor) stepCSI(b byte, last bool) {
	switch {
	case b >= 0x20 && b <= 0x3f:
		if len(e.seq) < maxSeq {
			e.seq = append(e.seq, b)
		}
	case b >= 0x40 && b <= 0x7e:
		e.state = ground
		e.csiKey(string(e.seq), b)
	default:
		// Not part of a sequence: drop what came before and read b again.
		e.state = ground
		e.stepGround(b, last)
	}
}

// csiKey handles the CSI sequence ESC [ params final; unknown ones are
// dropped.
func (e *Editor) csiKey(params string, final byte) {
	if final == '~' && (params == "200" || params == "201") {
		e.paste = params == "200"
		return
	}
	if e.paste {
		return
	}
	// A modifier of Alt (3) or Ctrl (5) on Left or Right moves by word.
	word := params == "1;3" || params == "1;5"
	switch {
	case final == 'A' && e.completion(CompletionUp):
	case final == 'B' && e.completion(CompletionDown):
	case final == 'A':
		e.lineOrHistoryUp()
	case final == 'B':
		e.lineOrHistoryDown()
	case final == 'C' && word:
		e.cursor = e.wordEnd()
	case final == 'C':
		e.right()
	case final == 'D' && word:
		e.cursor = e.wordStart(notWord)
	case final == 'D':
		e.left()
	case final == 'H', final == '~' && (params == "1" || params == "7"):
		e.cursor = e.lineStart()
	case final == 'F', final == '~' && (params == "4" || params == "8"):
		e.cursor = e.lineEnd()
	case final == '~' && params == "3":
		e.deleteForward()
	case final == 'u' && params == "13;2":
		e.insert('\n')
	}
}

func (e *Editor) completion(kind Kind) bool {
	if e.canComplete == nil || e.paste || e.recalled != len(e.history) {
		return false
	}
	text := string(e.buf)
	if !e.canComplete(text) {
		return false
	}
	e.events = append(e.events, Event{Kind: kind, Text: text})
	return true
}

func (e *Editor) ss3Key(final byte) {
	e.csiKey("", final)
}

// enter submits the buffer, continues a line ending in a backslash, or
// clears a blank buffer.
func (e *Editor) enter() {
	switch {
	case e.cursor == len(e.buf) && e.cursor > 0 && e.buf[e.cursor-1] == '\\':
		e.buf[e.cursor-1] = '\n'
	case strings.TrimSpace(string(e.buf)) == "":
		e.completion(Complete)
		e.Clear()
	default:
		e.events = append(e.events, Event{Kind: Submit, Text: string(e.buf)})
		e.Clear()
		e.endBrowsing()
	}
}

// insert adds r at the cursor.
func (e *Editor) insert(r rune) {
	n := utf8.RuneLen(r)
	if e.truncated || e.size+n > Limit {
		if !e.truncated {
			e.events = append(e.events, Event{Kind: Truncated})
			e.truncated = true
		}
		return
	}
	e.buf = slices.Insert(e.buf, e.cursor, r)
	e.cursor++
	e.size += n
}

// previous and next keep combining marks attached to their base character.
func (e *Editor) previous(pos int) int {
	if pos == 0 {
		return 0
	}
	pos--
	for pos > 0 && combining(e.buf[pos]) {
		pos--
	}
	return pos
}

func (e *Editor) next(pos int) int {
	if pos == len(e.buf) {
		return pos
	}
	pos++
	for pos < len(e.buf) && combining(e.buf[pos]) {
		pos++
	}
	return pos
}

func combining(r rune) bool { return unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc) }

func (e *Editor) left() { e.cursor = e.previous(e.cursor) }

func (e *Editor) right() { e.cursor = e.next(e.cursor) }

func (e *Editor) backspace() { e.delete(e.previous(e.cursor), e.cursor) }

func (e *Editor) deleteForward() { e.delete(e.cursor, e.next(e.cursor)) }

// delete removes buf[from:to] and leaves the cursor at from; the cursor
// must be within or at the edges of that range.
func (e *Editor) delete(from, to int) {
	for _, r := range e.buf[from:to] {
		e.size -= utf8.RuneLen(r)
	}
	e.buf = slices.Delete(e.buf, from, to)
	e.cursor = from
}

// lineStart returns the index of the first character of the cursor's line.
func (e *Editor) lineStart() int {
	i := e.cursor
	for i > 0 && e.buf[i-1] != '\n' {
		i--
	}
	return i
}

// lineEnd returns the index of the newline ending the cursor's line, or
// the end of the buffer.
func (e *Editor) lineEnd() int {
	i := e.cursor
	for i < len(e.buf) && e.buf[i] != '\n' {
		i++
	}
	return i
}

func (e *Editor) lineOrHistoryUp() {
	if !e.up() {
		e.recall(-1)
	}
}

func (e *Editor) lineOrHistoryDown() {
	if !e.down() {
		e.recall(1)
	}
}

// up moves to the line above, keeping the column where it can; it
// reports false on the first line.
func (e *Editor) up() bool {
	start := e.lineStart()
	if start == 0 {
		return false
	}
	col := e.lineColumn(start, e.cursor)
	e.cursor = start - 1
	e.cursor = e.atColumn(e.lineStart(), start-1, col)
	return true
}

// down moves to the line below, keeping the column where it can; it
// reports false on the last line.
func (e *Editor) down() bool {
	end := e.lineEnd()
	if end == len(e.buf) {
		return false
	}
	col := e.lineColumn(e.lineStart(), e.cursor)
	e.cursor = end + 1
	e.cursor = e.atColumn(end+1, e.lineEnd(), col)
	return true
}

func (e *Editor) lineColumn(start, end int) int {
	col := 0
	for _, r := range e.buf[start:end] {
		_, w := cell(r)
		col += w
	}
	return col
}

func (e *Editor) atColumn(start, end, col int) int {
	pos, width := start, 0
	for pos < end {
		next := min(e.next(pos), end)
		w := e.lineColumn(pos, next)
		if width+w > col {
			break
		}
		width += w
		pos = next
	}
	return pos
}

// notWord reports whether r is outside a word for word moves.
func notWord(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.Is(unicode.Mn, r)
}

// wordStart returns the start of the word before the cursor, where sep
// tells the characters between words.
func (e *Editor) wordStart(sep func(rune) bool) int {
	i := e.cursor
	for i > 0 && sep(e.buf[i-1]) {
		i--
	}
	for i > 0 && !sep(e.buf[i-1]) {
		i--
	}
	return i
}

// wordEnd returns the end of the word after the cursor.
func (e *Editor) wordEnd() int {
	i := e.cursor
	for i < len(e.buf) && notWord(e.buf[i]) {
		i++
	}
	for i < len(e.buf) && !notWord(e.buf[i]) {
		i++
	}
	return i
}

// Text returns the buffer.
func (e *Editor) Text() string { return string(e.buf) }

// Remember adds text to the history; blank text and consecutive
// duplicates are ignored.
// Browsing goes on undisturbed, so the draft is kept.
func (e *Editor) Remember(text string) {
	if strings.TrimSpace(text) == "" || len(e.history) > 0 && e.history[len(e.history)-1] == text {
		return
	}
	atDraft := e.recalled == len(e.history)
	e.history = append(e.history, text)
	if atDraft {
		e.recalled = len(e.history)
	}
}

// endBrowsing makes the next Up start again from the newest entry.
func (e *Editor) endBrowsing() {
	e.recalled, e.draft = len(e.history), ""
}

// recall moves by delta through the history; the position after the
// newest entry holds the draft.
func (e *Editor) recall(delta int) {
	next := e.recalled + delta
	if next < 0 || next > len(e.history) {
		return
	}
	if e.recalled == len(e.history) {
		e.draft = string(e.buf)
	}
	e.recalled = next
	if next == len(e.history) {
		e.Set(e.draft)
	} else {
		e.Set(e.history[next])
	}
}

// Set replaces the buffer and puts the cursor at the end.
func (e *Editor) Set(text string) {
	e.buf = []rune(text)
	e.cursor = len(e.buf)
	e.size = len(string(e.buf))
}

// Clear empties the buffer.
func (e *Editor) Clear() {
	e.buf, e.cursor, e.size = nil, 0, 0
}

// View renders the buffer in one row of at most width cells, scrolled
// horizontally to keep the cursor visible, and returns the cursor's cell.
func (e *Editor) View(width int) (row string, cursor int) {
	if width <= 0 {
		return "", 0
	}
	// Scroll so the cursor is in the last cell at most.
	cursor = e.cursorCol()
	start := max(0, cursor-(width-1))
	var b strings.Builder
	col, shown := 0, false
	for _, r := range e.buf {
		s, w := cell(r)
		switch {
		case w == 0:
			// A combining mark goes with its base character.
			if shown {
				b.WriteString(s)
			}
		case col >= start && col+w <= start+width:
			b.WriteString(s)
			shown = true
		case col < start && col+w > start:
			// A wide character cut at the left edge: show its visible half.
			b.WriteString(strings.Repeat(" ", col+w-start))
			shown = false
		default:
			shown = false
		}
		col += w
	}
	return b.String(), cursor - start
}

// cursorCol returns the cell of the cursor in the unscrolled row.
func (e *Editor) cursorCol() int {
	col := 0
	for _, r := range e.buf[:e.cursor] {
		_, w := cell(r)
		col += w
	}
	return col
}

// cell returns how r is shown and how many cells it takes.
func cell(r rune) (string, int) {
	switch {
	case r == '\n':
		return "⏎", 1
	case r == '\t':
		return " ", 1
	case unicode.IsControl(r):
		// Only Set can put these in the buffer; never show them raw.
		return "�", 1
	case unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return string(r), 0
	case unicode.Is(wide, r):
		return string(r), 2
	}
	return string(r), 1
}

// wide holds the main East Asian wide and fullwidth ranges and emoji,
// which terminals show in two cells.
var wide = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x1100, Hi: 0x115f, Stride: 1},
		{Lo: 0x231a, Hi: 0x231b, Stride: 1},
		{Lo: 0x2e80, Hi: 0x303e, Stride: 1},
		{Lo: 0x3041, Hi: 0x33ff, Stride: 1},
		{Lo: 0x3400, Hi: 0x4dbf, Stride: 1},
		{Lo: 0x4e00, Hi: 0x9fff, Stride: 1},
		{Lo: 0xa000, Hi: 0xa4cf, Stride: 1},
		{Lo: 0xac00, Hi: 0xd7a3, Stride: 1},
		{Lo: 0xf900, Hi: 0xfaff, Stride: 1},
		{Lo: 0xfe30, Hi: 0xfe4f, Stride: 1},
		{Lo: 0xff00, Hi: 0xff60, Stride: 1},
		{Lo: 0xffe0, Hi: 0xffe6, Stride: 1},
	},
	R32: []unicode.Range32{
		{Lo: 0x1f300, Hi: 0x1f64f, Stride: 1},
		{Lo: 0x1f680, Hi: 0x1f6ff, Stride: 1},
		{Lo: 0x1f900, Hi: 0x1f9ff, Stride: 1},
		{Lo: 0x20000, Hi: 0x2fffd, Stride: 1},
		{Lo: 0x30000, Hi: 0x3fffd, Stride: 1},
	},
}

// Frame renders a vertically scrolled, wrapped viewport. It returns rows and
// the cursor's zero-based row and display column, in that order. Newlines
// start rows; tabs and control characters are displayed as in View. A wide
// character that cannot fit in a one-cell row is displayed as a space.
// Non-positive dimensions return no rows and position (0, 0).
func (e *Editor) Frame(width, height int) (lines []string, row, col int) {
	if width <= 0 || height <= 0 {
		return nil, 0, 0
	}
	var b strings.Builder
	cells := 0
	flush := func() { lines = append(lines, b.String()); b.Reset(); cells = 0 }
	cursorSet := false
	for i, r := range e.buf {
		if r == '\n' {
			if i == e.cursor {
				row, col, cursorSet = len(lines), cells, true
			}
			flush()
			continue
		}
		s, w := cell(r)
		if w > width {
			s, w = " ", 1
		}
		if w > 0 && cells+w > width {
			flush()
		}
		if i == e.cursor {
			row, col, cursorSet = len(lines), cells, true
		}
		b.WriteString(s)
		cells += w
	}
	if !cursorSet {
		row, col = len(lines), cells
	}
	flush()
	// The insertion point at a full row needs its own cell, unless it is
	// before a newline, in which case it also needs an empty wrapped row.
	if col >= width {
		row++
		col = 0
		lines = append(lines, "")
		copy(lines[row+1:], lines[row:len(lines)-1])
		lines[row] = ""
	}
	start := max(0, row-height+1)
	end := min(len(lines), start+height)
	return lines[start:end], row - start, col
}
