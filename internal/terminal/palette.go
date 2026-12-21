package terminal

import "strings"

// paletteItem separates display text from the exact selected value. Model and
// conversation items must come from structured data, not inspection output.
type paletteItem struct{ label, detail, value string }

// palette is an inline picker; the caller owns input, rendering and cancellation.
type palette struct {
	items    []paletteItem
	matches  []int
	selected int
}

func newPalette(items []paletteItem) *palette {
	p := &palette{items: append([]paletteItem(nil), items...)}
	p.filter("")
	return p
}

func (p *palette) filter(query string) {
	p.matches = p.matches[:0]
	p.selected = 0
	query = strings.ToLower(query)
	for i, item := range p.items {
		if strings.Contains(strings.ToLower(item.label), query) || strings.Contains(strings.ToLower(item.detail), query) {
			p.matches = append(p.matches, i)
		}
	}
}

func (p *palette) move(delta int) {
	p.selected = min(max(p.selected+delta, 0), max(len(p.matches)-1, 0))
}

func (p *palette) current() (paletteItem, bool) {
	if len(p.matches) == 0 {
		return paletteItem{}, false
	}
	return p.items[p.matches[p.selected]], true
}

// lines returns safe single-line display text. Values are never rendered.
func (p *palette) lines(limit int) []string {
	if limit <= 0 || len(p.matches) == 0 {
		return nil
	}
	start := max(0, p.selected-limit+1)
	end := min(len(p.matches), start+limit)
	lines := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		item := p.items[p.matches[i]]
		marker := "  "
		if i == p.selected {
			marker = "> "
		}
		line := marker + paletteLine(item.label)
		if item.detail != "" {
			line += "  " + paletteLine(item.detail)
		}
		lines = append(lines, line)
	}
	return lines
}

func paletteLine(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(Visible(s), "\n", " "), "\t", " ")
}

// commandPalette derives entries from the session's help to avoid drift.
func commandPalette() *palette {
	var items []paletteItem
	seen := make(map[string]bool)
	for _, line := range strings.Split(help+"\n"+settingsHelp, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") || seen[fields[0]] {
			continue
		}
		name := fields[0]
		seen[name] = true
		items = append(items, paletteItem{label: name, detail: strings.TrimSpace(strings.TrimPrefix(line, name)), value: name})
	}
	return newPalette(items)
}

// commandCompletion applies only to the first slash-command word.
func commandCompletion(draft string) *palette {
	if !strings.HasPrefix(draft, "/") || strings.ContainsAny(draft, " \t\r\n") {
		return nil
	}
	p := commandPalette()
	p.matches = p.matches[:0]
	for i, item := range p.items {
		if strings.HasPrefix(item.label, draft) {
			p.matches = append(p.matches, i)
		}
	}
	if len(p.matches) == 1 && p.items[p.matches[0]].value == draft {
		return nil
	}
	return p
}
