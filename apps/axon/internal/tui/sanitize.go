package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Sanitize returns s with every C0 and C1 control character, DEL, and
// invalid UTF-8 byte written as visible text such as `\x1b`. Newline and tab
// are kept. Zero-width joiners and other format characters stay, because
// emoji sequences and some scripts need them.
func Sanitize(s string) string { return sanitize(s, true) }

// escapeAll is Sanitize without the exception for newline and tab.
func escapeAll(s string) string { return sanitize(s, false) }

func sanitize(s string, keepLayout bool) string {
	escape := func(r rune, size int) bool {
		if !keepLayout && (r == '\n' || r == '\t') {
			return true
		}
		return needsEscape(r, size)
	}
	clean := true
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if escape(r, size) {
			clean = false
			break
		}
		i += size
	}
	if clean {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case escape(r, size):
			fmt.Fprintf(&b, `\x%02x`, r)
		default:
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

func needsEscape(r rune, size int) bool {
	switch {
	case r == utf8.RuneError && size == 1:
		return true
	case r == '\n' || r == '\t':
		return false
	case r < 0x20 || r == 0x7f:
		return true
	case r >= 0x80 && r < 0xa0:
		return true
	}
	return false
}
