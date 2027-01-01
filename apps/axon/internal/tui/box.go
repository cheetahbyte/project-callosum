package tui

import "strings"

const (
	boxPlaceholder = "Ask anything…"
	boxPrompt      = "❯"
	boxIndent      = 4
	boxPadRight    = 2
	boxMinWidth    = boxIndent + boxPadRight + 3
)

const (
	borderSide = "│"
	borderFill = "─"
)

// borderStyle is the dim color of the box's frame.
const borderStyle = styleDim

func borderChar(c string) string { return borderStyle + c + styleReset }

// edgeRow is a horizontal edge of the box: left and right corners with fill
// between them, or only fill in a width too narrow for the corners.
func edgeRow(left, right string, width int) string {
	if width < 2 {
		return borderStyle + strings.Repeat(borderFill, max(0, width)) + styleReset
	}
	return borderStyle + left + strings.Repeat(borderFill, width-2) + right + styleReset
}

func boxTop(width int) string { return edgeRow("╭", "╮", width) }

func boxBottom(width int) string { return edgeRow("╰", "╯", width) }

// boxSeparator is the box's top edge while a panel sits on it.
func boxSeparator(width int) string { return edgeRow("├", "┤", width) }

// boxLeadCols is the column where text starts inside a box width cells wide:
// after the border, a space, the prompt and a space; after the border alone
// in a box too narrow for the padding; at the edge below three cells.
func boxLeadCols(width int) int {
	switch {
	case width >= boxMinWidth:
		return boxIndent
	case width >= 3:
		return 1
	}
	return 0
}

func boxTextWidth(width int) int {
	switch {
	case width >= boxMinWidth:
		return width - boxIndent - boxPadRight
	case width >= 3:
		return width - 2
	}
	return max(1, width)
}

// boxRow is one row of the input box: the border, the prompt on the first
// row or spaces under it, content cut to the text width, and the border at
// the right edge.
func boxRow(content string, width int, first bool) string {
	body := truncate(content, boxTextWidth(width))
	pad := spaces(boxTextWidth(width) - displayWidth(body))
	switch {
	case width >= boxMinWidth:
		lead := "  "
		if first {
			lead = styleDim + boxPrompt + styleReset + " "
		}
		return borderChar(borderSide) + " " + lead + body + pad + " " + borderChar(borderSide)
	case width >= 3:
		return borderChar(borderSide) + body + pad + borderChar(borderSide)
	}
	return body
}

// RenderBox draws the editor as the input box: a rounded border in a dim
// color, the editor's rows after a prompt, aligned under it on the rows that
// follow, including inline image markers. The editor's part is at least
// minRows rows, the ones after its text empty. An empty editor shows a dim
// placeholder. The cursor position is that of Render, moved to the text
// column.
func (e *Editor) RenderBox(width, minRows int) (lines []string, row, col int) {
	return e.renderBox(width, minRows, boxPlaceholder)
}

func (e *Editor) renderBox(width, minRows int, placeholder string) (lines []string, row, col int) {
	tw := max(1, boxTextWidth(width))
	rows, row, col := e.wrap(tw)
	if e.buf == "" {
		rows = []string{styleDim + placeholder + styleDimOff}
	}
	for len(rows) < minRows {
		rows = append(rows, "")
	}
	lines = append(lines, boxTop(width))
	for i, r := range rows {
		lines = append(lines, boxRow(r, width, i == 0))
	}
	lines = append(lines, boxBottom(width))
	return lines, row + 1, col + boxLeadCols(width)
}

// ClickBox moves the cursor to the cell at row and col of the box RenderBox
// drew width cells wide, both counted from its top left corner, and reports
// whether the cell is on one of the editor's rows. A cell past the end of a
// row puts the cursor at the row's end, and a row below the text at the end.
func (e *Editor) ClickBox(width, row, col int) bool {
	if row < 1 || col < 0 || col >= width {
		return false
	}
	e.cur = e.snapCursor(e.offsetAt(max(1, boxTextWidth(width)), row-1, col-boxLeadCols(width)))
	e.browse = -1
	return true
}

// UserBlock is a submitted message as it is committed: the text wrapped
// after a dim "❯" on the shade, continuation rows aligned under the text.
// Control characters are shown as text.
func UserBlock(text string, width int, shade string) []string {
	return userBlock(Sanitize(text), width, shade)
}

const (
	userLead     = 2
	userPadRight = 2
)

func userBlock(text string, width int, shade string) []string {
	return userRows(textRows(text, width), width, shade)
}

func textRows(text string, width int) []string {
	avail := max(1, width-userLead-userPadRight)
	var rows []string
	for _, line := range strings.Split(text, "\n") {
		rows = append(rows, MarkContinuations(wrapWords(line, avail, "", ""))...)
	}
	return rows
}

// userRows puts rows of content on the shade, the first after the prompt and
// the others under it. content may change foreground and intensity but must
// not reset all styles, because the shade runs to the end of the row.
func userRows(rows []string, width int, shade string) []string {
	lines := make([]string, 0, len(rows))
	for i, r := range rows {
		lead := "  "
		if i == 0 {
			lead = styleDim + "❯" + styleDimOff + " "
		}
		body := strings.TrimSuffix(truncate(r, max(1, width-userLead-userPadRight)), styleReset)
		pad := ""
		if shade != "" {
			pad = spaces(width - userLead - displayWidth(body))
		}
		lines = append(lines, shade+lead+BodyMark+body+pad+styleReset)
	}
	return lines
}

// HintRow is the row below the box: left starts in the column of the box's
// left border and right ends in that of its right border, when both fit with
// two cells between. When they do not, left gives way and right is shown from the
// start of the row, cut to fit. Without right, left is cut. A box too narrow
// for the padding uses the row from its edge, leaving the last column free.
func HintRow(width int, left, right string) string {
	lead, w := hintSpan(width)
	lw, rw := displayWidth(left), displayWidth(right)
	switch {
	case right == "":
		return spaces(lead) + truncate(left, w)
	case lw+2+rw <= w:
		return spaces(lead) + left + spaces(w-lw-rw) + right
	}
	return spaces(lead) + truncate(right, w)
}

// HintRoom is the width HintRow leaves for the right side next to left.
func HintRoom(width int, left string) int {
	_, w := hintSpan(width)
	return w - displayWidth(left) - 2
}

func hintSpan(width int) (lead, w int) {
	if width < boxMinWidth {
		return 0, max(1, width-1)
	}
	return 0, width
}
