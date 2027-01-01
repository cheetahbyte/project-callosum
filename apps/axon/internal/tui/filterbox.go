package tui

// FilterBox draws the input box showing the filter of an open picker instead
// of the editor's draft, with a dim placeholder while the filter is empty.
// The cursor is at the end of the filter.
func FilterBox(filter, placeholder string, width, minRows int) (lines []string, row, col int) {
	e := NewEditor(nil)
	e.SetText(filter)
	return e.renderBox(width, minRows, placeholder)
}
