package edit

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
)

// Edit specifies text to match and the text to replace it with.
type Edit struct {
	OldText string `json:"oldText"`
	NewText string `json:"newText"`
}

const bom = "\ufeff"

// Apply returns the new content, or an error naming the first edit that failed and why.
func Apply(content string, edits []Edit) (string, error) {
	out, _, _, err := apply(content, edits, "the file")
	return out, err
}

type replacement struct {
	edit       int
	start, end int // in the LF-normalized content
	newText    string
}

// apply also returns the lines its replacements added and removed, counted
// on the matched text, not on oldText.
func apply(content string, edits []Edit, path string) (out string, added, removed int, err error) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	if len(edits) == 0 {
		return "", 0, 0, errors.New("edit tool input is invalid. edits must contain at least one replacement")
	}
	prefix := ""
	if strings.HasPrefix(content, bom) {
		prefix, content = bom, content[len(bom):]
	}
	lf := strings.ReplaceAll(content, "\r\n", "\n")

	olds := make([]string, len(edits))
	for i, e := range edits {
		olds[i] = strings.ReplaceAll(e.OldText, "\r\n", "\n")
		if olds[i] == "" {
			return "", 0, 0, fmt.Errorf("edits[%d].oldText must not be empty in %s", i, path)
		}
	}

	var folded *foldedText
	reps := make([]replacement, 0, len(edits))
	var matchErrs []string
	contextBudget := 2048 // total bytes of new ambiguity context across the call
	for i, old := range olds {
		r := replacement{edit: i, newText: strings.ReplaceAll(edits[i].NewText, "\r\n", "\n")}
		m := findExact(lf, old)
		if m.count == 0 {
			if folded == nil {
				f := fold(lf)
				folded = &f
			}
			m = folded.find(fold(old).text)
		}
		switch m.count {
		case 0:
			msg := fmt.Sprintf("Could not find edits[%d] in %s. The oldText must match exactly including all whitespace and newlines.", i, path)
			if hint := closestMatchHint(lf, old); hint != "" {
				msg += "\n" + hint
			}
			matchErrs = append(matchErrs, msg)
		case 1:
			r.start, r.end = m.spans[0].start, m.spans[0].end
			reps = append(reps, r)
		default:
			matchErrs = append(matchErrs, m.duplicateMessage(lf, i, path, &contextBudget))
		}
	}
	if len(matchErrs) > 0 {
		return "", 0, 0, errors.New(strings.Join(matchErrs, "\n\n"))
	}

	sort.Slice(reps, func(a, b int) bool { return reps[a].start < reps[b].start })
	for k := 1; k < len(reps); k++ {
		prev, cur := reps[k-1], reps[k]
		if prev.end > cur.start {
			return "", 0, 0, fmt.Errorf("edits[%d] and edits[%d] overlap in %s. Merge them into one edit or target disjoint regions", prev.edit, cur.edit, path)
		}
	}

	out = splice(content, lf, reps)
	if out == content {
		if len(edits) == 1 {
			return "", 0, 0, fmt.Errorf("no changes made to %s. The replacement produced identical content. This might indicate an issue with special characters or the text not existing as expected", path)
		}
		return "", 0, 0, fmt.Errorf("no changes made to %s. The replacements produced identical content", path)
	}
	for _, r := range reps {
		added += core.CountLines(r.newText)
		removed += core.CountLines(lf[r.start:r.end])
	}
	return prefix + out, added, removed, nil
}

// Keep the full count but only a few locations for ambiguous edits.
type matches struct {
	count int
	spans [5]struct{ start, end int }
}

func (m *matches) add(start, end int) {
	if m.count < len(m.spans) {
		m.spans[m.count] = struct{ start, end int }{start, end}
	}
	m.count++
}

func (m matches) duplicateMessage(lf string, i int, path string, budget *int) string {
	const maxPreviews = 3
	var lines []string
	var nearby strings.Builder
	line, prev := 1, 0
	for j, span := range m.spans[:min(m.count, len(m.spans))] {
		line += strings.Count(lf[prev:span.start], "\n")
		prev = span.start
		lines = append(lines, fmt.Sprint(line))
		if j < maxPreviews && nearby.Len() < *budget {
			header := "\n\n"
			if nearby.Len() == 0 {
				header = "\nNearby source (limited):\n"
			}
			snippet := occurrenceSnippet(lf, span.start, span.end, line)
			if nearby.Len()+len(header)+len(snippet) <= *budget {
				nearby.WriteString(header)
				nearby.WriteString(snippet)
			}
		}
	}
	if m.count > len(lines) {
		lines = append(lines, fmt.Sprintf("and %d more", m.count-len(lines)))
	}
	*budget -= nearby.Len()
	return fmt.Sprintf("found %d occurrences of edits[%d] in %s at lines %s. Include surrounding text to make oldText unique%s", m.count, i, path, strings.Join(lines, ", "), nearby.String())
}

// Show the edges of the occurrence and only its immediate neighbors, without
// splitting the file into lines or dumping the middle of a large match.
func occurrenceSnippet(lf string, start, end, line int) string {
	last := end - 1 // a match ending at a newline occupies the preceding line
	firstStart := strings.LastIndexByte(lf[:start], '\n') + 1
	lastStart := strings.LastIndexByte(lf[:last], '\n') + 1
	firstEnd := lineEnd(lf, start)
	lastEnd := firstEnd
	var b strings.Builder
	if firstStart > 0 {
		prevEnd := firstStart - 1
		prevStart := strings.LastIndexByte(lf[:prevEnd], '\n') + 1
		fmt.Fprintf(&b, "%d: %s\n", line-1, ambiguityExcerpt(lf[prevStart:prevEnd], -1))
	}
	fmt.Fprintf(&b, "%d: %s", line, ambiguityExcerpt(lf[firstStart:firstEnd], start-firstStart))
	if lastStart > firstStart {
		lastEnd = lineEnd(lf, last)
		lastLine := line + strings.Count(lf[start:last], "\n")
		if lastLine > line+1 {
			b.WriteString("\n...")
		}
		fmt.Fprintf(&b, "\n%d: %s", lastLine, ambiguityExcerpt(lf[lastStart:lastEnd], last-lastStart))
		line = lastLine
	}
	if next := lastEnd + 1; next < len(lf) {
		fmt.Fprintf(&b, "\n%d: %s", line+1, ambiguityExcerpt(lf[next:lineEnd(lf, next)], -1))
	}
	return b.String()
}

func lineEnd(s string, from int) int {
	if n := strings.IndexByte(s[from:], '\n'); n >= 0 {
		return from + n
	}
	return len(s)
}

func ambiguityExcerpt(line string, anchor int) string {
	const maxBytes = 120
	const ellipsis = "..."
	if len(line) <= maxBytes {
		return line
	}
	if anchor < 0 {
		return "[long context line omitted]"
	}
	// Clip around the occurrence rather than dumping a prefix that might
	// be far from it. Reserve room for both markers and keep UTF-8 boundaries.
	const width = maxBytes - 2*len(ellipsis)
	lo := min(max(0, anchor-24), len(line)-width)
	hi := lo + width
	for lo < hi && !utf8.RuneStart(line[lo]) {
		lo++
	}
	for hi < len(line) && hi > lo && !utf8.RuneStart(line[hi]) {
		hi--
	}
	prefix, suffix := "", ""
	if lo > 0 {
		prefix = ellipsis
	}
	if hi < len(line) {
		suffix = ellipsis
	}
	return prefix + line[lo:hi] + suffix
}

// closestMatchHint locates the closest region in lf to old so the model can
// self-correct without an extra read round trip.
func closestMatchHint(lf, old string) string { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	fileLines := strings.Split(lf, "\n")
	oldLines := strings.Split(old, "\n")
	n := len(oldLines)
	if n == 0 || len(fileLines) == 0 {
		return ""
	}

	// First check for an exact trimmed-line sequence (pure indentation/whitespace mismatch).
	trimOld := make([]string, n)
	for i, l := range oldLines {
		trimOld[i] = strings.TrimSpace(l)
	}
	if len(fileLines) >= n {
		trimFile := make([]string, len(fileLines))
		for i, l := range fileLines {
			trimFile[i] = strings.TrimSpace(l)
		}
		for start := 0; start+n <= len(trimFile); start++ {
			allMatch := true
			for j := range n {
				if trimFile[start+j] != trimOld[j] {
					allMatch = false
					break
				}
			}
			if allMatch {
				return fmt.Sprintf("Closest match at lines %d-%d (differs only in indentation/whitespace):\n%s",
					start+1, start+n, formatNumberedSnippet(fileLines, start, n))
			}
		}

		// Fall back to the highest line-overlap window when at least 40% of lines match.
		bestStart, bestScore := -1, 0.0
		for start := 0; start+n <= len(trimFile); start++ {
			matched := 0
			for j := range n {
				if trimOld[j] == "" && trimFile[start+j] == "" {
					matched++
				} else if trimOld[j] != "" && trimFile[start+j] == trimOld[j] {
					matched++
				}
			}
			score := float64(matched) / float64(n)
			if score > bestScore {
				bestScore = score
				bestStart = start
			}
		}
		if bestStart >= 0 && bestScore >= 0.4 {
			return fmt.Sprintf("Closest match at lines %d-%d:\n%s",
				bestStart+1, bestStart+n, formatNumberedSnippet(fileLines, bestStart, n))
		}
	}

	// Single-line substring anchor fallback for modified lines.
	for _, needle := range trimOld {
		if len(needle) < 8 {
			continue
		}
		for idx, l := range fileLines {
			if strings.Contains(l, needle) {
				lo := max(0, idx-1)
				count := min(len(fileLines)-lo, max(n, 3))
				return fmt.Sprintf("Similar line found near lines %d-%d:\n%s",
					lo+1, lo+count, formatNumberedSnippet(fileLines, lo, count))
			}
		}
	}
	return ""
}

func formatNumberedSnippet(lines []string, start, count int) string {
	const maxSnippetLines = 20
	const maxSnippetBytes = 2048
	end := min(len(lines), start+min(count, maxSnippetLines))
	var b strings.Builder
	for i := start; i < end; i++ {
		line := fmt.Sprintf("%d: %s", i+1, lines[i])
		if b.Len()+len(line)+1 > maxSnippetBytes {
			b.WriteString("\n...")
			break
		}
		if i > start {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	if start+count > end {
		b.WriteString("\n...")
	}
	return b.String()
}

// findExact counts overlapping occurrences too: "aa" in "aaa" is ambiguous.
func findExact(s, sub string) (found matches) {
	for from := 0; from <= len(s); {
		i := strings.Index(s[from:], sub)
		if i < 0 {
			break
		}
		start := from + i
		found.add(start, start+len(sub))
		from = start + 1
	}
	return found
}

// splice applies replacements located in lf to the original content, so text
// outside them keeps its bytes and line endings.
func splice(content, lf string, reps []replacement) string {
	var lfAt []int // LF-space offset of the "\n" of each CRLF
	if len(lf) != len(content) {
		for i, n := 0, 0; ; n++ {
			j := strings.Index(content[i:], "\r\n")
			if j < 0 {
				break
			}
			lfAt = append(lfAt, i+j+1-n-1)
			i += j + 2
		}
	}
	toOrig := func(off int) int {
		return off + sort.SearchInts(lfAt, off)
	}
	var b strings.Builder
	b.Grow(len(content))
	pos := 0
	for _, r := range reps {
		start := toOrig(r.start)
		b.WriteString(content[pos:start])
		text := r.newText
		if len(lfAt) > 0 && lineEndingAt(content, start) == "\r\n" {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		b.WriteString(text)
		pos = toOrig(r.end)
	}
	b.WriteString(content[pos:])
	return b.String()
}

// lineEndingAt is the ending of the line containing offset, or of the line
// before it when the last line is unterminated.
func lineEndingAt(content string, offset int) string {
	nl := strings.IndexByte(content[offset:], '\n')
	if nl >= 0 {
		nl += offset
	} else {
		nl = strings.LastIndexByte(content[:offset], '\n')
	}
	if nl > 0 && content[nl-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}
