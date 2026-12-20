package terminal

import (
	"io"
	"strings"
	"sync"
	"time"
)

const (
	eraseLine = "\r\x1b[2K"
	dimOn     = "\x1b[2m"
	dimOff    = "\x1b[0m"
)

// screen writes answers to out and everything else to err. On a terminal
// both reach one device, so it tracks whether the cursor is mid-line and
// erases the transient status before anything else is written.
type screen struct {
	mu       sync.Mutex
	out, err io.Writer
	styled   bool // err is a terminal: transient status allowed
	color    bool
	midLine  io.Writer // the stream that left the cursor mid-line, or nil
	status   string    // the status line shown, if any
}

func (s *screen) write(w io.Writer, text string) {
	if text == "" {
		return
	}
	s.clearStatus()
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

func (s *screen) dim(text string) string {
	if s.color {
		return dimOn + text + dimOff
	}
	return text
}

// text writes answer text.
func (s *screen) text(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.write(s.out, text)
}

// line writes a permanent line to err, starting a new line first if the
// cursor is mid-line. A dim line is dimmed when color is on.
func (s *screen) line(text string, dim bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newline()
	if dim {
		text = s.dim(text)
	}
	s.write(s.err, text+"\n")
}

func (s *screen) newline() {
	if s.midLine != nil {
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
// cursor is mid-line: answer text is still being written there.
func (s *screen) showStatus(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.styled || s.midLine != nil || text == s.status {
		return
	}
	_, _ = io.WriteString(s.err, eraseLine+s.dim(text))
	s.status = text
}

// end leaves the cursor at the start of a line.
func (s *screen) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clearStatus()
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
	sw.s.write(sw.w, string(p))
	return len(p), nil
}

// short rounds a duration reported by the command for display.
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
