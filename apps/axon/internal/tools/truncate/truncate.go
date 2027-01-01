// Package truncate limits tool output by line and byte count.
package truncate

import "strings"

// MaxLines is the default line limit for tool output.
const MaxLines = 2000

// MaxBytes is the default byte limit for tool output.
const MaxBytes = 50 * 1024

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
