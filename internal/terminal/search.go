package terminal

import (
	"strings"
	"unicode"
)

const (
	transcriptMaxLines        = 2000
	transcriptMaxLineRunes    = 4096
	transcriptMaxSnippetRunes = 160
	transcriptMaxResults      = 100
)

// transcript holds a bounded, local snapshot of text supplied by the renderer.
// Each add is a complete record; embedded newlines create separate searchable lines.
// It is owned by the terminal session and is not safe for concurrent use.
type transcript struct{ lines []string }

func (t *transcript) add(text string) {
	for _, line := range strings.Split(Visible(text), "\n") {
		if line == "" {
			continue
		}
		r := []rune(line)
		if len(r) > transcriptMaxLineRunes {
			r = r[len(r)-transcriptMaxLineRunes:]
		}
		if len(t.lines) == transcriptMaxLines {
			copy(t.lines, t.lines[1:])
			t.lines = t.lines[:len(t.lines)-1]
		}
		t.lines = append(t.lines, string(r))
	}
}

// search returns at most one hit per line, newest first. Like Axon, lowercase
// queries match case-insensitively; queries containing uppercase match exactly.
// The item value is the retained line, not a cursor or persistent identifier.
func (t *transcript) search(query string) []paletteItem {
	if query == "" {
		return nil
	}
	fold := strings.IndexFunc(query, unicode.IsUpper) < 0
	if fold {
		query = strings.ToLower(query)
	}
	var items []paletteItem
	for i := len(t.lines) - 1; i >= 0 && len(items) < transcriptMaxResults; i-- {
		line := t.lines[i]
		haystack := line
		if fold {
			haystack = strings.ToLower(line)
		}
		at := strings.Index(haystack, query)
		if at < 0 {
			continue
		}
		pos := len([]rune(haystack[:at]))
		runes := []rune(line)
		start := max(0, pos-transcriptMaxSnippetRunes/2)
		end := min(len(runes), start+transcriptMaxSnippetRunes)
		items = append(items, paletteItem{label: string(runes[start:end]), value: line})
	}
	return items
}
