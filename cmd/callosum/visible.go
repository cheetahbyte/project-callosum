package main

import (
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-isatty"
)

// Visible returns text as it is safe to show on a terminal. Text from a
// model, a tool or a saved record is data: an escape sequence in it must
// not move the cursor, recolor the screen, set the window title, write
// the clipboard or ring the bell. Control characters other than newline
// and tab are shown in caret notation instead (ESC as ^[, an 8-bit
// control as ^[ and its 7-bit form, DEL as ^?), so they stay noticeable.
// A carriage return before a newline or at the end is dropped; any other
// one, which would let later text overwrite the line, is shown as ^M.
// Invalid UTF-8 is shown as U+FFFD.
func Visible(text string) string {
	if isVisibleText(text) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + 8)
	for i, r := range text {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == '\r':
			if rest := text[i+1:]; rest != "" && rest[0] != '\n' {
				b.WriteString("^M")
			}
		case r < 0x20:
			b.WriteByte('^')
			b.WriteRune(r + 0x40)
		case r == 0x7f:
			b.WriteString("^?")
		case r >= 0x80 && r <= 0x9f:
			b.WriteString("^[")
			b.WriteRune(r - 0x40)
		default:
			b.WriteRune(r) // utf8.RuneError for an invalid byte
		}
	}
	return b.String()
}

// isVisibleText reports whether Visible would return text unchanged.
func isVisibleText(text string) bool {
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c < 0x20 && c != '\n' && c != '\t', c == 0x7f:
			return false
		case c == 0xc2 && i+1 < len(text) && text[i+1] <= 0x9f:
			return false // an 8-bit control, U+0080 to U+009F
		}
	}
	return utf8.ValidString(text)
}

// VisibleWriter returns a writer that writes each write to w as Visible
// shows it. Use it for output that goes to a terminal; a pipe or a file
// gets the text unchanged.
func VisibleWriter(w io.Writer) io.Writer { return visibleWriter{w} }

type visibleWriter struct{ w io.Writer }

func (v visibleWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(v.w, Visible(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func safeOutput(f *os.File) io.Writer {
	if isatty.IsTerminal(f.Fd()) {
		return VisibleWriter(f)
	}
	return f
}
