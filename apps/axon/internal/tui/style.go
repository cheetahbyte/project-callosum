package tui

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

const (
	styleReset      = "\x1b[0m"
	styleBold       = "\x1b[1m"
	styleBoldOff    = "\x1b[22m"
	styleDim        = "\x1b[2m"
	styleDimOff     = "\x1b[22m"
	styleItalic     = "\x1b[3m"
	styleItalicOff  = "\x1b[23m"
	styleStrike     = "\x1b[9m"
	styleStrikeOff  = "\x1b[29m"
	styleCode       = "\x1b[36m"
	styleCodeOff    = "\x1b[39m"
	styleLink       = "\x1b[4;34m"
	styleLinkOff    = "\x1b[24;39m"
	styleHeading    = "\x1b[1;35m"
	styleHeadingOff = "\x1b[22;39m"
	styleSelected   = "\x1b[7m"
	styleSelectOff  = "\x1b[27m"
)

// Styles for callers that draw their own lines.
const (
	StyleReset = styleReset
	StyleBold  = styleBold
	StyleDim   = styleDim
	StyleWarn  = "\x1b[33m"
	StyleError = "\x1b[31m"
	StyleTool  = "\x1b[1;36m"

	StyleItalic = styleItalic
)

type tokenKind int

const (
	tokText tokenKind = iota
	tokSpace
	tokEsc
)

type token struct {
	s    string
	w    int
	kind tokenKind
}

// scan splits s into grapheme clusters with their display widths, and SGR
// and OSC 8 sequences of width zero. Any other control character, including a lone
// escape byte, is returned as visible text, so nothing scan yields can move
// the cursor.
func scan(s string, fn func(t token)) {
	state := -1
	for len(s) > 0 {
		if s[0] == 0x1b {
			if n := escLen(s); n > 0 {
				fn(token{s: s[:n], kind: tokEsc})
				s = s[n:]
				state = -1
				continue
			}
			fn(token{s: `\x1b`, w: 4})
			s = s[1:]
			state = -1
			continue
		}
		// Printable ASCII stands alone before another ASCII byte. Leave
		// the last byte before Unicode to uniseg: it may start a cluster.
		if printableASCII(s[0]) && (len(s) == 1 || s[1] < utf8.RuneSelf) {
			kind := tokText
			if s[0] == ' ' {
				kind = tokSpace
			}
			fn(token{s: s[:1], w: 1, kind: kind})
			s, state = s[1:], -1
			continue
		}
		var cluster string
		var w int
		cluster, s, w, state = uniseg.FirstGraphemeClusterInString(s, state)
		switch {
		case cluster == " ":
			fn(token{s: " ", w: 1, kind: tokSpace})
		case cluster == "\t":
			fn(token{s: "    ", w: 4, kind: tokSpace})
		case hasControl(cluster):
			v := escapeAll(cluster)
			fn(token{s: v, w: len(v)})
		default:
			fn(token{s: cluster, w: w})
		}
	}
}

// escLen is the length of the sequence of width zero at the start of s: an
// SGR sequence or a hyperlink this process wrote.
func escLen(s string) int {
	if n := sgrLen(s); n > 0 {
		return n
	}
	return linkSeqLen(s)
}

func sgrLen(s string) int {
	if len(s) < 3 || s[0] != 0x1b || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 'm':
			return i + 1
		case c >= '0' && c <= '9', c == ';', c == ':':
		default:
			return 0
		}
	}
	return 0
}

func printableASCII(c byte) bool { return ' ' <= c && c <= '~' }

func hasControl(s string) bool {
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\n' || r == '\t' || needsEscape(r, size) {
			return true
		}
		i += size
	}
	return false
}

func tokens(s string) []token {
	var ts []token
	scan(s, func(t token) { ts = append(ts, t) })
	return ts
}

// TextWidth is the display width of s in cells, styling sequences counting
// as zero.
func TextWidth(s string) int { return displayWidth(s) }

func displayWidth(s string) int {
	w := 0
	scan(s, func(t token) { w += t.w })
	return w
}

// safeLine rebuilds s from scan's tokens and closes any style or hyperlink it
// leaves open.
func safeLine(s string) string {
	var b strings.Builder
	styled, link := false, false
	scan(s, func(t token) {
		if t.kind == tokEsc {
			if isLinkSeq(t.s) {
				link = !isLinkClose(t.s)
			} else {
				styled = t.s != styleReset
			}
		}
		b.WriteString(t.s)
	})
	if link {
		b.WriteString(linkClose)
	}
	if styled {
		b.WriteString(styleReset)
	}
	return b.String()
}

// rowWriter builds rows of styled text and carries open styles and the open
// hyperlink across row breaks: each row ends with a reset and the link's
// close, and the next one replays the styles written since the last reset
// and opens the link again.
type rowWriter struct {
	rows   []string
	widths []int
	cur    strings.Builder
	curW   int
	active sgrState
	cont   string
	contW  int
}

func (r *rowWriter) esc(s string) {
	r.cur.WriteString(s)
	r.active.apply(s)
}

// sgrState is the set of text attributes that a run of SGR sequences leaves
// on, and the hyperlink that is open, so that a row break can replay exactly
// those and nothing that was already switched off.
type sgrState struct {
	bold, dim, italic, under, strike, reverse bool
	fg, bg                                    string
	link                                      string
}

// closing ends what is on at the end of a row.
func (s *sgrState) closing() string {
	c := ""
	if s.link != "" {
		c = linkClose
	}
	if a := *s; (sgrState{link: a.link}) != a {
		c += styleReset
	}
	return c
}

func (s *sgrState) apply(seq string) {
	if isLinkSeq(seq) {
		s.link = ""
		if !isLinkClose(seq) {
			s.link = seq
		}
		return
	}
	params := strings.Split(seq[2:len(seq)-1], ";")
	for i := 0; i < len(params); i++ {
		p, _, _ := strings.Cut(params[i], ":")
		switch n, _ := strconv.Atoi(p); {
		case p == "" || n == 0:
			*s = sgrState{}
		case n == 1:
			s.bold = true
		case n == 2:
			s.dim = true
		case n == 3:
			s.italic = true
		case n == 4:
			s.under = true
		case n == 7:
			s.reverse = true
		case n == 9:
			s.strike = true
		case n == 22:
			s.bold, s.dim = false, false
		case n == 23:
			s.italic = false
		case n == 24:
			s.under = false
		case n == 27:
			s.reverse = false
		case n == 29:
			s.strike = false
		case n == 39:
			s.fg = ""
		case n == 49:
			s.bg = ""
		case n == 38 || n == 48:
			end := skipColor(params, i)
			color := strings.Join(params[i:end+1], ";")
			if n == 38 {
				s.fg = color
			} else {
				s.bg = color
			}
			i = end
		case n >= 30 && n <= 37 || n >= 90 && n <= 97:
			s.fg = p
		case n >= 40 && n <= 47 || n >= 100 && n <= 107:
			s.bg = p
		}
	}
}

func (s *sgrState) replay() string {
	var p []string
	for _, a := range []struct {
		on   bool
		code string
	}{{s.bold, "1"}, {s.dim, "2"}, {s.italic, "3"}, {s.under, "4"}, {s.reverse, "7"}, {s.strike, "9"}} {
		if a.on {
			p = append(p, a.code)
		}
	}
	if s.fg != "" {
		p = append(p, s.fg)
	}
	if s.bg != "" {
		p = append(p, s.bg)
	}
	if len(p) == 0 {
		return s.link
	}
	return "\x1b[" + strings.Join(p, ";") + "m" + s.link
}

func (r *rowWriter) text(s string, w int) {
	r.cur.WriteString(s)
	r.curW += w
}

func (r *rowWriter) endRow() {
	r.cur.WriteString(r.active.closing())
	r.rows = append(r.rows, r.cur.String())
	r.widths = append(r.widths, r.curW)
	r.cur.Reset()
	r.cur.WriteString(r.cont)
	r.curW = r.contW
	r.cur.WriteString(r.active.replay())
}

func (r *rowWriter) finish() ([]string, []int) {
	r.cur.WriteString(r.active.closing())
	r.rows = append(r.rows, r.cur.String())
	r.widths = append(r.widths, r.curW)
	return r.rows, r.widths
}

// splitRows cuts a line into rows of at most width cells, breaking between
// grapheme clusters the way a terminal's autowrap does. It returns at least
// one row.
func splitRows(line string, width int) ([]string, []int) {
	r := &rowWriter{}
	scan(line, func(t token) {
		if t.kind == tokEsc {
			r.esc(t.s)
			return
		}
		if width > 0 && r.curW > 0 && r.curW+t.w > width {
			r.endRow()
		}
		r.text(t.s, t.w)
	})
	return r.finish()
}

var wrapTokenPool = sync.Pool{New: func() any { return new([]token) }}

// wrapWords wraps body into rows of at most width cells at spaces, breaking
// inside a word only when it is wider than a row. The first row starts with
// first and every later row with cont; both must close their own styles.
func wrapWords(body string, width int, first, cont string) []string { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	r := &rowWriter{cont: cont, contW: displayWidth(cont)}
	r.cur.WriteString(first)
	r.curW = displayWidth(first)
	start := r.curW
	rowStart := func() int {
		if len(r.rows) == 0 {
			return start
		}
		return r.contW
	}
	buf := wrapTokenPool.Get().(*[]token)
	ts := *buf
	scan(body, func(t token) { ts = append(ts, t) })
	defer func() {
		// Don't retain paragraph text or unusually large buffers between paints.
		if cap(ts) <= 4096 {
			clear(ts)
			*buf = ts[:0]
			wrapTokenPool.Put(buf)
		}
	}()
	writeGap := func(gap []token, withSpaces bool) {
		for _, p := range gap {
			if p.kind == tokEsc {
				r.esc(p.s)
			} else if withSpaces {
				r.text(p.s, p.w)
			}
		}
	}
	for i := 0; i < len(ts); {
		// Keep style changes even when dropping spaces at a line break.
		gapStart, sw := i, 0
		for i < len(ts) && ts[i].kind != tokText {
			sw += ts[i].w
			i++
		}
		gap := ts[gapStart:i]
		if i == len(ts) {
			writeGap(gap, false)
			break
		}
		j, ww := i, 0
		for j < len(ts) && ts[j].kind != tokSpace {
			ww += ts[j].w
			j++
		}
		if width <= 0 || r.curW+sw+ww <= width {
			writeGap(gap, true)
			for _, t := range ts[i:j] {
				if t.kind == tokEsc {
					r.esc(t.s)
				} else {
					r.text(t.s, t.w)
				}
			}
			i = j
			continue
		}
		writeGap(gap, false)
		if r.curW > rowStart() {
			r.endRow()
			if r.curW+ww <= width {
				continue
			}
		}
		for _, t := range ts[i:j] {
			if t.kind == tokEsc {
				r.esc(t.s)
				continue
			}
			if r.curW > rowStart() && r.curW+t.w > width {
				r.endRow()
			}
			r.text(t.s, t.w)
		}
		i = j
	}
	rows, _ := r.finish()
	return rows
}

// Truncate cuts s to at most width cells, ending it with an ellipsis when
// anything was cut, and closes the styles it leaves open.
func Truncate(s string, width int) string { return truncate(s, width) }

// truncate cuts s to at most width cells, ending it with an ellipsis when
// anything was cut.
func truncate(s string, width int) string {
	if len(s) <= width {
		i := 0
		for i < len(s) && printableASCII(s[i]) {
			i++
		}
		if i == len(s) {
			return s
		}
	}
	ts := tokens(s)
	total := 0
	for _, t := range ts {
		total += t.w
	}
	if total <= width {
		return safeLine(s)
	}
	var b strings.Builder
	styled, link := false, false
	w := 0
	for _, t := range ts {
		if t.kind == tokEsc {
			if isLinkSeq(t.s) {
				link = !isLinkClose(t.s)
			} else {
				styled = true
			}
			b.WriteString(t.s)
			continue
		}
		if w+t.w > width-1 {
			break
		}
		b.WriteString(t.s)
		w += t.w
	}
	if width > 0 {
		b.WriteString("…")
	}
	if link {
		b.WriteString(linkClose)
	}
	if styled {
		b.WriteString(styleReset)
	}
	return b.String()
}

func spaces(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(" ", n)
}

// fillRow ends a row that is still drawn on a background with an erase to
// the end of the line, which paints the background up to the right edge
// without padding the row with spaces. A row that already fills the width
// needs none; erasing from the last column would blank its last cell.
func fillRow(row string, width int) string {
	body, w, bg := openBackground(row)
	if !bg || w >= width {
		return row
	}
	return body + eraseLine + styleReset
}

// padRow is fillRow with spaces instead of an erase, for a row that must
// stop short of the right edge.
func padRow(row string, width int) string {
	body, w, bg := openBackground(row)
	if !bg || w >= width {
		return row
	}
	return body + spaces(width-w) + styleReset
}

// openBackground returns row without its final reset, its display width, and
// whether a background color is still on at its end.
func openBackground(row string) (body string, w int, bg bool) {
	ts := tokens(row)
	n := len(ts)
	if n > 0 && ts[n-1].kind == tokEsc && ts[n-1].s == styleReset {
		n--
	}
	var b strings.Builder
	for _, t := range ts[:n] {
		if t.kind == tokEsc {
			if !isLinkSeq(t.s) {
				bg = sgrBackground(t.s, bg)
			}
		} else {
			w += t.w
		}
		b.WriteString(t.s)
	}
	return b.String(), w, bg
}

const eraseLine = "\x1b[K"

// sgrBackground applies the SGR sequence seq to whether a background color is
// set.
func sgrBackground(seq string, on bool) bool {
	params := strings.Split(seq[2:len(seq)-1], ";")
	for i := 0; i < len(params); i++ {
		p, _, _ := strings.Cut(params[i], ":")
		switch {
		case p == "" || p == "0" || p == "49":
			on = false
		case p == "48":
			on = true
			i = skipColor(params, i)
		case p == "38":
			i = skipColor(params, i)
		case len(p) == 2 && p[0] == '4' && p[1] <= '7', len(p) == 3 && p[:2] == "10" && p[2] <= '7':
			on = true
		}
	}
	return on
}

// skipColor returns the index of the last parameter of the extended color
// that starts at params[i].
func skipColor(params []string, i int) int {
	if strings.Contains(params[i], ":") || i+1 >= len(params) {
		return i
	}
	switch params[i+1] {
	case "5":
		return min(i+2, len(params)-1)
	case "2":
		return min(i+4, len(params)-1)
	}
	return i
}
