package tui

import "strings"

// PlainText returns markdown as one line of text without its markers, for
// summaries that cannot show formatting.
func PlainText(s string) string {
	var parts []string
	for _, raw := range strings.Split(prepare(s), "\n") {
		_, rest := quoteDepth(strings.TrimSuffix(raw, "\r"))
		t := strings.TrimSpace(rest)
		switch {
		case t == "" || isRule(t) || openFence(t) != nil:
			continue
		case isTableLine(t):
			if _, ok := delimiterRow(t); ok {
				continue
			}
			t = strings.Join(splitCells(t), " ")
		default:
			if _, text, ok := heading(t); ok {
				t = text
			} else if _, _, text, ok := listItem(t); ok {
				t = text
			}
		}
		parts = append(parts, t)
	}
	return strings.Join(strings.Fields(inlineText(strings.Join(parts, " "), true, false)), " ")
}

// StripInline removes the inline markers from one line of text and shows
// links as their text, keeping the line's block markers and spacing.
func StripInline(s string) string { return inlineText(prepare(s), true, false) }

// RenderMarkdown renders a whole text at width and returns its lines.
func RenderMarkdown(text string, width int) []string {
	m := NewMarkdown(width)
	return append(m.Write(text), m.Flush()...)
}
