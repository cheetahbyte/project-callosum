package tui

// HelpRow is one line of the key overview: a key and what it does.
type HelpRow struct{ Key, What string }

// Help is a panel that lists keys, with a title and no selection.
type Help struct{ rows []HelpRow }

// NewHelp returns a shortcut panel for the given rows.
func NewHelp(rows []HelpRow) *Help { return &Help{rows: rows} }

// RenderMenu draws the title row and as many of the rows as maxRows leaves.
func (h *Help) RenderMenu(width, maxRows int) []string {
	if maxRows < 1 {
		return nil
	}
	l := newPanelLayout(width)
	lines := []string{l.title("Shortcuts", "any key closes")}
	es := make([]panelEntry, 0, len(h.rows))
	for _, r := range h.rows[:min(len(h.rows), maxRows-1)] {
		es = append(es, panelEntry{label: escapeAll(r.Key), detail: escapeAll(r.What)})
	}
	if len(es) == 0 {
		return lines
	}
	return append(lines, l.entries(es, -1, false, false, false)...)
}
