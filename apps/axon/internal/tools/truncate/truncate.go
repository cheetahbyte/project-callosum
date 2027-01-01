// Package truncate limits tool output by line and byte count.
package truncate

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// MaxLines is the default line limit for tool output.
const MaxLines = 2000

// MaxBytes is the default byte limit for tool output.
const MaxBytes = 50 * 1024

// FormatSize writes a byte count as tool results show it: 512B, 1.5KB, 2.0MB.
func FormatSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1fMB", float64(n)/(1024*1024))
}

// Result describes the lines kept. When Head keeps nothing because the first
// line alone exceeds maxBytes, FirstLine and LastLine are 0. Tail keeps the
// end of an oversized last line instead.
type Result struct {
	Text       string
	Truncated  bool
	TotalLines int
	FirstLine  int // 1-based, of the lines kept
	LastLine   int
}

// A final newline terminates the last line rather than starting another.
func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return 1 + strings.Count(strings.TrimSuffix(s, "\n"), "\n")
}

func untruncated(s string, total int) Result {
	r := Result{Text: s, TotalLines: total, LastLine: total}
	if total > 0 {
		r.FirstLine = 1
	}
	return r
}

// Head retains the leading whole lines that fit within the limits.
func Head(s string, maxLines, maxBytes int) Result {
	total := lineCount(s)
	if total <= maxLines && len(s) <= maxBytes {
		return untruncated(s, total)
	}
	text := strings.TrimSuffix(s, "\n")
	end, n := 0, 0
	for start := 0; n < total && n < maxLines; start = end + 1 {
		line, _, _ := strings.Cut(text[start:], "\n")
		if start+len(line) > maxBytes {
			break
		}
		end = start + len(line)
		n++
	}
	r := Result{Text: strings.Clone(text[:end]), Truncated: true, TotalLines: total, LastLine: n}
	if n > 0 {
		r.FirstLine = 1
	}
	return r
}

// Tail retains the trailing lines that fit, shortening the last line if necessary.
func Tail(s string, maxLines, maxBytes int) Result {
	total := lineCount(s)
	if total <= maxLines && len(s) <= maxBytes {
		return untruncated(s, total)
	}
	text := strings.TrimSuffix(s, "\n")
	start, n := len(text), 0
	for end := len(text); n < total && n < maxLines; end = start - 1 {
		i := strings.LastIndexByte(text[:end], '\n') + 1
		if len(text)-i > maxBytes {
			break
		}
		start = i
		n++
	}
	if n == 0 {
		start = strings.LastIndexByte(text, '\n') + 1
		text = tailBytes(text[start:], maxBytes)
		n = 1
	} else {
		text = text[start:]
	}
	return Result{Text: strings.Clone(text), Truncated: true, TotalLines: total, FirstLine: total - n + 1, LastLine: total}
}

func tailBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}
