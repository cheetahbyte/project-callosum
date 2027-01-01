package tui

import "strings"

// Dim shows a styled row faint: it switches dim on, and again after every
// sequence that switches it off, so that colors and bold inside the row do
// not undo it.
func Dim(row string) string {
	var b strings.Builder
	b.WriteString(styleDim)
	scan(row, func(t token) {
		b.WriteString(t.s)
		if t.kind == tokEsc && !isLinkSeq(t.s) && offsetsDim(t.s) {
			b.WriteString(styleDim)
		}
	})
	b.WriteString(styleReset)
	return b.String()
}

func offsetsDim(seq string) bool {
	for _, p := range strings.Split(seq[2:len(seq)-1], ";") {
		if p == "" || p == "0" || p == "22" {
			return true
		}
	}
	return false
}
