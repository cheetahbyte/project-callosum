package terminal

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	eraseLine  = "\r\x1b[2K"
	dimOn      = "\x1b[2m"
	dimOff     = "\x1b[0m"
	eraseBelow = "\x1b[J"
	pasteOn    = "\x1b[?2004h"
	pasteOff   = "\x1b[?2004l"
)

// screen writes answers to out and everything else to err. On a terminal
// both reach one device, so it tracks whether the cursor is mid-line and
// erases the transient status before anything else is written.
//
// In editor mode (live) it keeps a live region of a few rows at the bottom
// of err instead: it is erased before any permanent output and drawn again
// by draw. With outLive, out is the same terminal and answer text since its
// last newline is shown in the region's first row until the line ends.
//
// Text that reaches a terminal (out with outTerm, err when styled) is shown
// as Visible shows it; only the screen's own sequences control it.
type screen struct {
	mu       sync.Mutex
	out, err io.Writer
	styled   bool // err is a terminal: transient status allowed
	outTerm  bool // out is a terminal
	color    bool
	midLine  io.Writer // the stream that left the cursor mid-line, or nil
	status   string    // the status line shown, if any

	transcript transcript
	live       bool
	outLive    bool
	width      func() int // of the terminal, or nil for 80
	open       string     // answer text after its last newline (outLive)
	tail       string     // incomplete UTF-8 or trailing CR in live answer text
	rows       int        // live rows on screen; 0 when erased
	cursorUp   int        // rows above the bottom of the live region
	drawn      string     // the region as last drawn
}

func (s *screen) write(w io.Writer, text string) {
	if text == "" {
		return
	}
	if s.live && w == s.out && !s.outLive {
		// Out is another device: the live region stays.
		_, _ = io.WriteString(w, text)
		s.midLine = nil
		if !strings.HasSuffix(text, "\n") {
			s.midLine = w
		}
		return
	}
	s.clearStatus()
	s.erase()
	_, _ = io.WriteString(w, text)
	s.midLine = nil
	if !strings.HasSuffix(text, "\n") {
		s.midLine = w
	}
}

func (s *screen) clearStatus() {
	if s.status != "" {
		_, _ = io.WriteString(s.err, eraseLine)
		s.status = ""
	}
}

// erase removes the live region; the cursor is on its last row.
func (s *screen) erase() {
	if s.rows == 0 {
		return
	}
	up := ""
	if n := s.rows - 1 - s.cursorUp; n > 0 {
		up = fmt.Sprintf("\x1b[%dA", n)
	}
	_, _ = io.WriteString(s.err, "\r"+up+eraseBelow)
	s.rows = 0
}

func (s *screen) dim(text string) string {
	if s.color {
		return dimOn + text + dimOff
	}
	return text
}

// shown returns text to write to w: Visible if w is a terminal.
func (s *screen) shown(w io.Writer, text string) string {
	if w == s.out && s.outTerm || w == s.err && s.styled {
		return Visible(text)
	}
	return text
}

// text writes answer text.
func (s *screen) text(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.live || !s.outLive {
		s.write(s.out, s.shown(s.out, text))
		return
	}
	// Event boundaries need not coincide with UTF-8 characters or CRLF.
	// Keep the incomplete suffix until the next event before sanitizing it.
	text = s.tail + text
	s.tail = ""
	cut := len(text)
	if cut > 0 && text[cut-1] == '\r' {
		cut--
	}
	for i := max(0, cut-utf8.UTFMax+1); i < cut; i++ {
		if utf8.RuneStart(text[i]) && !utf8.FullRuneInString(text[i:cut]) {
			cut = i
			break
		}
	}
	s.tail = text[cut:]
	s.open += s.shown(s.out, text[:cut])
	for {
		i := strings.IndexByte(s.open, '\n')
		if i < 0 {
			break
		}
		s.transcript.add(s.open[:i])
		s.write(s.out, s.open[:i+1])
		s.open = s.open[i+1:]
	}
	// Wrap at the last space that fits, so the open row never wraps.
	limit := s.cols() - 1
	for cells(s.open) > limit {
		cut := fit(s.open, limit)
		line, rest := s.open[:cut], s.open[cut:]
		if i := strings.LastIndexByte(line, ' '); i > 0 {
			line, rest = s.open[:i], s.open[i+1:]
		}
		s.transcript.add(line)
		s.write(s.out, line+"\n")
		s.open = rest
	}
}

// breakAnswer writes an open answer line of the live region permanently,
// so that a line of the run that follows it keeps the order.
func (s *screen) breakAnswer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushOpen()
}

func (s *screen) flushOpen() {
	if s.tail != "" {
		s.open += s.shown(s.out, s.tail)
		s.tail = ""
	}
	if s.open != "" {
		open := s.open
		s.open = ""
		s.transcript.add(open)
		s.write(s.out, open+"\n")
	}
}

// endAnswer ends the answer text with a newline if it has none.
func (s *screen) endAnswer() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushOpen()
	if s.midLine == s.out {
		s.write(s.out, "\n")
	}
}

// line writes a permanent line to err, starting a new line first if the
// cursor is mid-line. A dim line is dimmed when color is on.
func (s *screen) line(text string, dim bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newline()
	text = s.shown(s.err, text)
	if s.live {
		s.transcript.add(text)
	}
	if dim {
		text = s.dim(text)
	}
	s.write(s.err, text+"\n")
}

// newline ends a line left open on the terminal. In editor mode, answer
// text written to another device is left alone.
func (s *screen) newline() {
	if s.midLine != nil && (!s.live || s.midLine == s.err || s.outLive) {
		s.write(s.midLine, "\n")
	}
}

// prompt writes an input prompt to err.
func (s *screen) prompt(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newline()
	s.write(s.err, text)
}

// typed records that the user ended a line on the terminal, whose echo
// moved the cursor to the next line.
func (s *screen) typed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.midLine = nil
}

// showStatus shows a transient status line on a terminal, unless the
// cursor is mid-line: answer text is still being written there. It is
// fitted to the width, so that erasing its row erases all of it.
func (s *screen) showStatus(parts ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text := fitParts(parts, s.cols()-1)
	if !s.styled || s.midLine != nil || text == s.status {
		return
	}
	_, _ = io.WriteString(s.err, eraseLine+s.dim(text))
	s.status = text
}

// fitParts joins the parts of a status with " · " in width cells. The
// first is always shown, cut if it must be; a later part that does not
// fit whole is left out, so that no part is shown cut off.
func fitParts(parts []string, width int) string {
	if len(parts) == 0 {
		return ""
	}
	text := prefix(Visible(parts[0]), width)
	n := cells(text)
	for _, p := range parts[1:] {
		p = Visible(p)
		if w := 3 + cells(p); p != "" && n+w <= width {
			text += " · " + prefix(p, w)
			n += w
		}
	}
	return text
}

func (s *screen) cols() int {
	if s.width == nil {
		return 80
	}
	return max(s.width(), 2)
}

// draw shows the live region: the open answer line, the status if any
// (its parts fitted as fitParts does) and the input row, a dim label and
// " > " followed by the input that view renders in the given width, with
// the cursor at the cell view returns. Each row is cut to one cell less
// than the width, so it never wraps.
func (s *screen) draw(status []string, label string, view func(width int) (string, int), menu ...string) {
	s.drawFrame(status, label, func(width int) ([]string, int, int) {
		input, cursor := view(width)
		return []string{input}, 0, cursor
	}, menu...)
}

func (s *screen) drawFrame(status []string, label string, view func(int) ([]string, int, int), menu ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := s.cols() - 1
	var rows []string
	if s.open != "" {
		rows = append(rows, prefix(s.open, limit))
	}
	if len(status) > 0 {
		rows = append(rows, s.dim(fitParts(status, limit)))
	}
	for _, line := range menu {
		rows = append(rows, prefix(line, limit))
	}
	// Keep the familiar label and prompt inside an Axon-style rounded box.
	// Very narrow terminals fall back to the original unboxed input row.
	boxed := limit >= 24 && len(status) == 0
	inner := limit
	if boxed {
		inner -= 4 // border and space on each side
		rows = append(rows, s.dim("╭"+strings.Repeat("─", limit-2)+"╮"))
	}
	room := max(inner/3, 1)
	label = prefix(Visible(label), max(inner-3-room, 0))
	used := cells(label) + 3
	input, cursorRow, cursor := view(max(inner-used, 1))
	cursorUp := len(input) - 1 - cursorRow
	for i, line := range input {
		lead := strings.Repeat(" ", used)
		if i == 0 {
			lead = s.dim(label) + " > "
		}
		body := lead + line
		if boxed {
			body = fmt.Sprintf("\x1b[%dC", limit-1) + s.dim("│") + "\r" + s.dim("│") + " " + body + "\r"
		}
		rows = append(rows, body)
	}
	if boxed {
		used += 2
		rows = append(rows, s.dim("╰"+strings.Repeat("─", limit-2)+"╯"))
		cursorUp++
	}
	region := strings.Join(rows, "\n") + "\r"
	if cursorUp > 0 {
		region += fmt.Sprintf("\x1b[%dA", cursorUp)
	}
	if col := used + cursor; col > 0 {
		region += fmt.Sprintf("\x1b[%dC", col)
	}
	if s.rows > 0 && region == s.drawn {
		return
	}
	s.erase()
	s.newline()
	_, _ = io.WriteString(s.err, region)
	s.rows, s.drawn, s.cursorUp = len(rows), region, cursorUp
}

// bracketedPaste switches the terminal's bracketed paste mode.
func (s *screen) bracketedPaste(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on {
		_, _ = io.WriteString(s.err, pasteOn)
	} else {
		_, _ = io.WriteString(s.err, pasteOff)
	}
}

// end leaves the cursor at the start of a line.
func (s *screen) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearStatus()
	s.erase()
	s.flushOpen()
	s.newline()
}

// writer returns w as an io.Writer that keeps the screen's state.
func (s *screen) writer(w io.Writer) io.Writer { return screenWriter{s, w} }

type screenWriter struct {
	s *screen
	w io.Writer
}

func (sw screenWriter) Write(p []byte) (int, error) {
	sw.s.mu.Lock()
	defer sw.s.mu.Unlock()
	text := sw.s.shown(sw.w, string(p))
	if sw.s.live && (sw.w == sw.s.err || sw.w == sw.s.out && sw.s.outLive) {
		sw.s.transcript.add(text)
	}
	sw.s.write(sw.w, text)
	return len(p), nil
}

// cells returns how many terminal cells text takes in a live row, where
// control characters are not shown.
func cells(text string) int {
	n := 0
	for _, r := range text {
		n += cellWidth(r)
	}
	return n
}

// prefix returns the longest start of text that fits in width cells, with
// tabs shown as a space and other control characters left out.
func prefix(text string, width int) string {
	var b strings.Builder
	n := 0
	for _, r := range text {
		w := cellWidth(r)
		if n+w > width {
			break
		}
		n += w
		switch {
		case r == '\t':
			b.WriteByte(' ')
		case w > 0 || !unicode.IsControl(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// fit returns the length in bytes of the longest start of text that fits
// in width cells, but at least one character.
func fit(text string, width int) int {
	n := 0
	for i, r := range text {
		n += cellWidth(r)
		if n > width && i > 0 {
			return i
		}
	}
	return len(text)
}

func cellWidth(r rune) int {
	switch {
	case r == '\t':
		return 1
	case unicode.IsControl(r), unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf):
		return 0
	case wide(r):
		return 2
	}
	return 1
}

// wide reports the main East Asian wide and fullwidth ranges and emoji,
// which terminals show in two cells.
func wide(r rune) bool {
	return r >= 0x1100 && (r <= 0x115f ||
		r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 ||
		r >= 0xf900 && r <= 0xfaff || r >= 0xfe30 && r <= 0xfe4f ||
		r >= 0xff00 && r <= 0xff60 || r >= 0xffe0 && r <= 0xffe6 ||
		r >= 0x1f300 && r <= 0x1faff || r >= 0x20000 && r <= 0x3fffd)
}

// short rounds a reported duration for display.
func short(elapsed string) string {
	d, err := time.ParseDuration(elapsed)
	if err != nil {
		return elapsed
	}
	return round(d).String()
}

func round(d time.Duration) time.Duration {
	if d >= time.Second {
		return d.Round(100 * time.Millisecond)
	}
	return d.Round(time.Millisecond)
}
