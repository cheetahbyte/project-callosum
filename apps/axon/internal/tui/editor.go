package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/cheetahbyte/axon/internal/core"
)

const (
	promptFirst = "> "
	promptCont  = "  "
	promptWidth = 2
)

// Editor is a multi-line input buffer edited by grapheme cluster. The cursor
// is a byte offset into the buffer.
type Editor struct {
	buf          string
	cur          int
	history      *History
	browse       int
	draft        string
	atts         []core.Image
	markers      []imageMarker
	draftAtts    []core.Image
	draftMarkers []imageMarker
}

// NewEditor returns an empty editor. history may be nil.
func NewEditor(history *History) *Editor { return &Editor{history: history, browse: -1} }

// Text returns the current contents of the editor buffer.
func (e *Editor) Text() string { return e.buf }

// SetText replaces the buffer and puts the cursor at its end.
func (e *Editor) SetText(s string) {
	e.SetTextAt(s, len(s))
}

// Cursor is the cursor's byte offset in the text.
func (e *Editor) Cursor() int { return e.cur }

// SetTextAt replaces the buffer and puts the cursor at the byte offset cur.
func (e *Editor) SetTextAt(s string, cur int) {
	e.replaceText(s)
	e.cur, e.browse = e.snapCursor(min(max(cur, 0), len(e.buf))), -1
}

// Handle applies one key. Enter and Alt+Enter submit a buffer that is not
// blank: the text is returned with ok set, added to the history, and the
// buffer is cleared. The caller tells the two apart by the key.
func (e *Editor) Handle(k Key) (submitted string, ok bool) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	if k.Paste != "" {
		e.insert(k.Paste)
		return "", false
	}
	if k.Rune != 0 {
		if !k.Alt {
			e.insert(string(k.Rune))
			return "", false
		}
		switch k.Rune {
		case 'b':
			e.cur = e.wordLeft()
		case 'f':
			e.cur = e.wordRight()
		case 'd':
			e.delete(e.cur, e.wordRight())
		}
		return "", false
	}
	switch k.Name {
	case "enter":
		if !k.Alt && e.cur > 0 && e.buf[e.cur-1] == '\\' {
			e.delete(e.cur-1, e.cur)
			e.insert("\n")
			return "", false
		}
		if strings.TrimSpace(e.buf) == "" && len(e.atts) == 0 {
			return "", false
		}
		text := trimTrailingBlankLines(e.buf)
		e.history.Add(trimTrailingBlankLines(e.textWithoutMarkers()))
		e.buf, e.cur, e.browse, e.draft = "", 0, -1, ""
		e.markers, e.draftAtts, e.draftMarkers = nil, nil, nil
		return text, true
	case "shift+enter", "ctrl+j":
		e.insert("\n")
	case "backspace":
		if k.Alt {
			e.delete(e.wordLeft(), e.cur)
		} else {
			e.delete(e.prevBoundary(e.cur), e.cur)
		}
	case "delete", "ctrl+d":
		e.delete(e.cur, e.nextBoundary(e.cur))
	case "left", "ctrl+b":
		if k.Alt {
			e.cur = e.wordLeft()
		} else {
			e.cur = e.prevBoundary(e.cur)
		}
	case "right", "ctrl+f":
		if k.Alt {
			e.cur = e.wordRight()
		} else {
			e.cur = e.nextBoundary(e.cur)
		}
	case "ctrl+left":
		e.cur = e.wordLeft()
	case "ctrl+right":
		e.cur = e.wordRight()
	case "home", "ctrl+a":
		e.cur = e.lineStart(e.cur)
	case "end", "ctrl+e":
		e.cur = e.lineEnd(e.cur)
	case "ctrl+k":
		end := e.lineEnd(e.cur)
		if end == e.cur && end < len(e.buf) {
			end++
		}
		e.delete(e.cur, end)
	case "ctrl+u":
		e.delete(e.lineStart(e.cur), e.cur)
	case "ctrl+w":
		e.delete(e.wordLeft(), e.cur)
	case "up":
		if start := e.lineStart(e.cur); start > 0 {
			e.cur = e.atColumn(e.lineStart(start-1), e.column())
		} else {
			e.older()
		}
	case "down":
		if end := e.lineEnd(e.cur); end < len(e.buf) {
			e.cur = e.atColumn(end+1, e.column())
		} else {
			e.newer()
		}
	}
	e.cur = e.snapCursor(e.cur)
	return "", false
}

// trimTrailingBlankLines drops the newlines and whitespace-only lines at the
// end of s and keeps the spaces on its last non-blank line.
func trimTrailingBlankLines(s string) string {
	body := strings.TrimRight(s, " \t\r\n")
	rest, _, _ := strings.Cut(s[len(body):], "\n")
	return body + strings.TrimRight(rest, "\r")
}

func (e *Editor) insert(s string) {
	for i := range e.markers {
		if e.markers[i].start >= e.cur {
			e.markers[i].start += len(s)
			e.markers[i].end += len(s)
		}
	}
	e.buf = e.buf[:e.cur] + s + e.buf[e.cur:]
	e.cur += len(s)
}

func (e *Editor) delete(from, to int) {
	if from >= to {
		return
	}
	for _, m := range e.markers {
		if from < m.end && to > m.start {
			from, to = min(from, m.start), max(to, m.end)
		}
	}
	var markers []imageMarker
	var imgs []core.Image
	for i, m := range e.markers {
		if from < m.end && to > m.start {
			continue
		}
		if m.start >= to {
			m.start -= to - from
			m.end -= to - from
		}
		markers = append(markers, m)
		imgs = append(imgs, e.atts[i])
	}
	e.buf = e.buf[:from] + e.buf[to:]
	e.cur = from
	if len(e.markers) > 0 {
		e.atts = imgs
	}
	e.markers = markers
	e.renumberMarkers()
}

func (e *Editor) older() {
	n := e.history.len()
	if n == 0 || e.browse == 0 {
		return
	}
	if e.browse < 0 {
		e.draft = e.buf
		e.draftAtts, e.draftMarkers = e.atts, e.markers
		e.browse = n
	}
	e.browse--
	e.buf = e.history.at(e.browse)
	e.atts, e.markers = nil, nil
	e.cur = len(e.buf)
}

func (e *Editor) newer() {
	if e.browse < 0 {
		return
	}
	e.browse++
	if e.browse >= e.history.len() {
		e.buf, e.browse = e.draft, -1
		e.atts, e.markers = e.draftAtts, e.draftMarkers
		e.draftAtts, e.draftMarkers = nil, nil
	} else {
		e.buf = e.history.at(e.browse)
		e.atts, e.markers = nil, nil
	}
	e.cur = len(e.buf)
}

// boundaries returns the byte offsets of the grapheme cluster boundaries of
// the buffer, including 0 and len(buf).
func (e *Editor) boundaries() []int {
	b := []int{0}
	s, state, off := e.buf, -1, 0
	for len(s) > 0 {
		var c string
		c, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		off += len(c)
		if e.snapCursor(off) == off {
			b = append(b, off)
		}
	}
	return b
}

func (e *Editor) prevBoundary(pos int) int {
	if pos <= 0 {
		return 0
	}
	if pos <= len(e.buf) && e.buf[pos-1] < utf8.RuneSelf &&
		(pos < 2 || (e.buf[pos-2] < utf8.RuneSelf && e.buf[pos-2] != '\r')) &&
		e.snapCursor(pos-1) == pos-1 {
		return pos - 1
	}
	prev := 0
	for _, b := range e.boundaries() {
		if b >= pos {
			break
		}
		prev = b
	}
	return prev
}

func (e *Editor) nextBoundary(pos int) int {
	if pos >= len(e.buf) {
		return len(e.buf)
	}
	if pos >= 0 && e.buf[pos] < utf8.RuneSelf && e.buf[pos] != '\r' &&
		(pos+1 >= len(e.buf) || e.buf[pos+1] < utf8.RuneSelf) &&
		e.snapCursor(pos+1) == pos+1 {
		return pos + 1
	}
	for _, b := range e.boundaries() {
		if b > pos {
			return b
		}
	}
	return len(e.buf)
}

type charClass int

const (
	classSpace charClass = iota
	classWord
	classPunct
)

func classOf(cluster string) charClass {
	r, _ := utf8.DecodeRuneInString(cluster)
	switch {
	case unicode.IsSpace(r):
		return classSpace
	case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r >= 0x80 && !unicode.IsPunct(r) && !unicode.IsSymbol(r):
		return classWord
	}
	return classPunct
}

// wordLeft is the start of the word before the cursor: spaces are skipped,
// then clusters of the class of the one found.
func (e *Editor) wordLeft() int {
	bs := e.boundaries()
	i := len(bs) - 1
	for i > 0 && bs[i] > e.cur {
		i--
	}
	for i > 0 && classOf(e.buf[bs[i-1]:bs[i]]) == classSpace {
		i--
	}
	if i == 0 {
		return 0
	}
	class := classOf(e.buf[bs[i-1]:bs[i]])
	for i > 0 && classOf(e.buf[bs[i-1]:bs[i]]) == class {
		i--
	}
	return bs[i]
}

func (e *Editor) wordRight() int {
	bs := e.boundaries()
	i := 0
	for i < len(bs)-1 && bs[i] < e.cur {
		i++
	}
	for i < len(bs)-1 && classOf(e.buf[bs[i]:bs[i+1]]) == classSpace {
		i++
	}
	if i == len(bs)-1 {
		return len(e.buf)
	}
	class := classOf(e.buf[bs[i]:bs[i+1]])
	for i < len(bs)-1 && classOf(e.buf[bs[i]:bs[i+1]]) == class {
		i++
	}
	return bs[i]
}

func (e *Editor) lineStart(pos int) int {
	return strings.LastIndexByte(e.buf[:pos], '\n') + 1
}

func (e *Editor) lineEnd(pos int) int {
	if i := strings.IndexByte(e.buf[pos:], '\n'); i >= 0 {
		return pos + i
	}
	return len(e.buf)
}

// column is the display width of the current line before the cursor.
func (e *Editor) column() int {
	w := 0
	for _, c := range clustersOf(e.buf[e.lineStart(e.cur):e.cur]) {
		_, cw := displayCluster(c)
		w += cw
	}
	return w
}

// atColumn is the offset in the line starting at start that is closest to
// display column col without passing it.
func (e *Editor) atColumn(start, col int) int {
	end := e.lineEnd(start)
	pos, w := start, 0
	for _, c := range clustersOf(e.buf[start:end]) {
		_, cw := displayCluster(c)
		if w+cw > col {
			break
		}
		w += cw
		pos += len(c)
	}
	return pos
}

func clustersOf(s string) []string {
	var out []string
	state := -1
	for len(s) > 0 {
		var c string
		c, s, _, state = uniseg.FirstGraphemeClusterInString(s, state)
		out = append(out, c)
	}
	return out
}

// displayCluster is how a buffer cluster is drawn: a tab as four spaces and
// a control character as visible text.
func displayCluster(c string) (string, int) {
	switch {
	case c == "\t":
		return "    ", 4
	case hasControl(c):
		v := escapeAll(c)
		return v, len(v)
	}
	return c, uniseg.StringWidth(c)
}

// Render wraps the buffer to width behind a "> " prompt and returns the rows
// with the cursor's row and display column. Every row fits in width and
// the cursor column is always less than width.
func (e *Editor) Render(width int) (lines []string, row, col int) {
	lines, row, col = e.wrap(max(1, width-promptWidth-1))
	for i := range lines {
		prefix := promptCont
		if i == 0 {
			prefix = promptFirst
		}
		lines[i] = prefix + lines[i]
	}
	return lines, row, col + promptWidth
}

// offsetAt is the offset that wrap draws at row and display column col: the
// start of the cluster on that cell, the row's end past its last cluster, and
// the buffer's end below the last row.
func (e *Editor) offsetAt(avail, row, col int) int {
	r, curW, off := 0, 0, 0
	for li, line := range strings.Split(e.buf, "\n") {
		if li > 0 {
			if r == row {
				return off
			}
			r, curW = r+1, 0
			off++
		}
		for _, c := range clustersOf(line) {
			_, w := displayCluster(c)
			if curW > 0 && curW+w > avail {
				if r == row {
					return off
				}
				r, curW = r+1, 0
			}
			if r == row && col < curW+w {
				return off
			}
			curW += w
			off += len(c)
		}
	}
	return off
}

// wrap breaks the buffer into rows of at most avail cells, and returns the
// cursor's row and its display column within the row's text.
func (e *Editor) wrap(avail int) (lines []string, row, col int) {
	var cur strings.Builder
	curW := 0
	endRow := func() {
		lines = append(lines, cur.String())
		cur.Reset()
		curW = 0
	}
	off := 0
	row, col = -1, 0
	for li, line := range strings.Split(e.buf, "\n") {
		if li > 0 {
			endRow()
			off++
		}
		for _, c := range clustersOf(line) {
			v, w := displayCluster(c)
			if curW > 0 && curW+w > avail {
				endRow()
			}
			if off == e.cur {
				row, col = len(lines), curW
			}
			cur.WriteString(v)
			curW += w
			off += len(c)
		}
		if off == e.cur && row < 0 {
			row, col = len(lines), curW
		}
	}
	lines = append(lines, cur.String())
	if row < 0 {
		row, col = len(lines)-1, curW
	}
	return lines, row, col
}
