package tui

import (
	"strings"
)

const maxAtRefs = 20

// FindAtToken reports the @file token the cursor ends: an @ at the start of
// the text or after whitespace, followed by the text up to the cursor with
// no whitespace, or by a quote and the text up to the cursor with no closing
// quote. Typed is the text after the @, without the quote.
func FindAtToken(text string, cur int) (CompleteToken, bool) {
	if cur < 1 || cur > len(text) || cur < len(text) && !isSpaceByte(text[cur]) {
		return CompleteToken{}, false
	}
	ls := strings.LastIndexByte(text[:cur], '\n') + 1
	line := text[ls:cur]
	if i := strings.LastIndex(line, `@"`); i >= 0 && !strings.Contains(line[i+2:], `"`) && (ls+i == 0 || isSpaceByte(text[ls+i-1])) {
		return CompleteToken{ls + i, cur, line[i+2:], false}, true
	}
	start := cur
	for start > 0 && !isSpaceByte(text[start-1]) {
		start--
	}
	if start == cur || text[start] != '@' {
		return CompleteToken{}, false
	}
	return CompleteToken{start, cur, text[start+1 : cur], false}, true
}

// AtValue is the text that refers to path in a message: @path, or
// @"path" when the path holds whitespace.
func AtValue(path string) string {
	if strings.ContainsAny(path, " \t\r\n") {
		return `@"` + path + `"`
	}
	return "@" + path
}

// AtRef is an @path reference in a message: text[Start:End] is the whole
// token and Path the file it names.
type AtRef struct {
	Start, End int
	Path       string
}

// ScanAtRefs returns the first references of text, at most maxAtRefs.
func ScanAtRefs(text string) []AtRef {
	var refs []AtRef
	for i := 0; i < len(text) && len(refs) < maxAtRefs; i++ {
		if text[i] != '@' || i > 0 && !isSpaceByte(text[i-1]) || i+1 >= len(text) || isSpaceByte(text[i+1]) {
			continue
		}
		end := i + 1
		if text[end] == '"' {
			q := strings.IndexAny(text[end+1:], "\"\n")
			if q < 0 || text[end+1+q] != '"' || q == 0 {
				continue
			}
			refs = append(refs, AtRef{i, end + q + 2, text[end+1 : end+1+q]})
			i = end + q + 1
			continue
		}
		for end < len(text) && !isSpaceByte(text[end]) {
			end++
		}
		refs = append(refs, AtRef{i, end, text[i+1 : end]})
		i = end
	}
	return refs
}

// MarkAtRefs writes the references of text that exist in the accent color.
// A path followed by punctuation counts without it.
func MarkAtRefs(text string, exists func(path string) bool) string {
	refs := ScanAtRefs(text)
	if len(refs) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, r := range refs {
		end, path := r.End, r.Path
		if text[r.Start+1] != '"' && !exists(path) {
			path = strings.TrimRight(path, ".,;:!?)]}'")
			end = r.Start + 1 + len(path)
		}
		if path == "" || !exists(path) {
			continue
		}
		b.WriteString(text[last:r.Start])
		b.WriteString(StyleAccent + text[r.Start:end] + StyleFgOff)
		last = end
	}
	b.WriteString(text[last:])
	return b.String()
}

// ShortenPath cuts a slash-separated path to width cells so that the file
// name stays: leading directories become an ellipsis first, and a name that
// is still too wide loses its start.
func ShortenPath(path string, width int) string {
	if displayWidth(path) <= width {
		return path
	}
	trail := ""
	if len(path) > 1 && strings.HasSuffix(path, "/") {
		path, trail = path[:len(path)-1], "/"
	}
	parts := strings.Split(path, "/")
	for k := 1; k < len(parts)-1; k++ {
		if s := "…/" + strings.Join(parts[k:], "/") + trail; displayWidth(s) <= width {
			return s
		}
	}
	name := parts[len(parts)-1] + trail
	if s := "…/" + name; len(parts) > 1 && displayWidth(s) <= width {
		return s
	}
	cs := clustersOf(name)
	w, i := 1, len(cs)
	for i > 0 {
		cw := displayWidth(cs[i-1])
		if w+cw > width {
			break
		}
		w += cw
		i--
	}
	return "…" + strings.Join(cs[i:], "")
}
