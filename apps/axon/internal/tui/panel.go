package tui

import "strings"

// Panel is a list drawn as a panel attached to the top of the input box, with
// no background of its own: the completion menu, a picker, or a question.
type Panel interface {
	RenderMenu(width, maxRows int) []string
}

// panelLayout places rows inside a panel of width cells: the box's side
// borders and text column, and a gutter at the left for the selection marker.
// A panel too narrow for the borders has none.
type panelLayout struct {
	width, content int
	bordered       bool
}

const (
	panelTail   = 3
	panelMarker = "❯"
)

func newPanelLayout(width int) panelLayout {
	if width < boxMinWidth {
		return panelLayout{width: width, content: width}
	}
	return panelLayout{width: width, content: max(1, width-boxIndent-panelTail-1), bordered: true}
}

// TitledPanel is a panel whose top edge carries a title.
type TitledPanel interface {
	Panel
	PanelTitle(width int) string
}

// panelTitle is the title p puts in its top edge, or "".
func panelTitle(p Panel, width int) string {
	if t, ok := p.(TitledPanel); ok {
		return t.PanelTitle(width)
	}
	return ""
}

// panelTop is the edge a bordered panel starts with, or nothing.
func (l panelLayout) top() []string {
	if !l.bordered {
		return nil
	}
	return []string{boxTop(l.width)}
}

// titledTop is the top edge with title set into it after the corner, cut
// to fit, or the plain edge when title is empty or too wide to show any of.
func (l panelLayout) titledTop(title string) string {
	room := l.width - 6
	if title == "" || room < 4 {
		return boxTop(l.width)
	}
	t := truncate(title, room)
	fill := l.width - 4 - displayWidth(t) - 1
	return borderChar("╭─ ") + t + styleReset + borderChar(" "+strings.Repeat(borderFill, max(0, fill))+"╮")
}

// attach returns rows with the panel's top edge, carrying title when it is
// set, and the box's top edge to use under it, so that panel and box read
// as one frame.
func (l panelLayout) attach(rows []string, title string) (panel []string, separator string, ok bool) {
	if !l.bordered || len(rows) == 0 {
		return rows, "", false
	}
	return append([]string{l.titledTop(title)}, rows...), boxSeparator(l.width), true
}

// row is text, already styled and at most content cells wide, on one panel
// row. The selected row has the marker in the gutter, under the prompt of the
// box. A dim arrow at the right end says that more rows lie beyond.
func (l panelLayout) row(text string, sel bool, arrow string) string {
	var b strings.Builder
	inner, lead := l.width, 0
	if l.bordered {
		inner, lead = l.width-2, boxIndent-1
		b.WriteString(borderChar(borderSide))
		gutter := " "
		if sel {
			gutter = StyleAccent + panelMarker + StyleFgOff
		}
		b.WriteString(" " + gutter + " ")
	}
	b.WriteString(text + spaces(l.content-displayWidth(text)))
	tail := inner - lead - l.content
	switch {
	case arrow == "" || !l.bordered:
		b.WriteString(spaces(tail))
	default:
		b.WriteString(" " + styleDim + arrow + styleDimOff + spaces(tail-2))
	}
	b.WriteString(styleReset)
	if l.bordered {
		b.WriteString(borderChar(borderSide))
	}
	return b.String()
}

// title is the first row of a panel: the title in bold and, when it fits,
// note dim at the right end.
func (l panelLayout) title(title, note string) string {
	t := truncate(escapeAll(title), l.content)
	text := styleBold + t + styleBoldOff
	if w := l.content - displayWidth(t) - displayWidth(note); note != "" && w >= 2 {
		text += spaces(w) + styleDim + note + styleDimOff
	}
	return l.row(text, false, "")
}

// text is a row of plain styled text, cut to the column.
func (l panelLayout) text(s string) string {
	return l.row(truncate(s, l.content), false, "")
}

// panelEntry is one selectable row: label, then detail in a second aligned
// column, then right at the right end. file, when set, draws the label
// column itself.
type panelEntry struct {
	label, detail, right string
	mark                 bool
	note                 bool
	file                 func(width int, sel bool) string
}

const panelMarkWidth = 2

// entries draws the entries of a window of a list; at is the index of the
// selected one in es, or -1, and more says whether rows lie above or below.
// With marks, every row reserves a column that shows a dot for marked ones.
func (l panelLayout) entries(es []panelEntry, at int, above, below, marks bool) []string { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	marks = marks && l.content >= 4*panelMarkWidth
	avail := l.content
	if marks {
		avail -= panelMarkWidth
	}
	labelW, rightW, anyDetail, anyFile := 0, 0, false, false
	for _, e := range es {
		labelW = max(labelW, displayWidth(e.label))
		rightW = max(rightW, displayWidth(e.right))
		anyDetail = anyDetail || e.detail != ""
		anyFile = anyFile || e.file != nil
	}
	rightCol := 0
	if rightW > 0 && avail-rightW-menuGap >= min(labelW, 10) {
		rightCol = rightW + menuGap
	} else {
		rightW = 0
	}
	switch {
	case anyFile:
		labelW = avail
	case anyDetail:
		labelW = min(labelW, max(1, (avail-rightCol)/2))
	default:
		labelW = min(labelW, max(1, avail-rightCol))
	}
	descW := avail - rightCol - labelW - menuGap
	lines := make([]string, 0, len(es))
	for i, e := range es {
		sel := i == at && !e.note
		var text string
		if e.file != nil {
			text = e.file(labelW, sel)
		} else {
			label := truncate(e.label, labelW)
			text = label + spaces(labelW-displayWidth(label))
		}
		desc := styleDim
		if sel {
			desc = StyleFgOff
			if e.file == nil {
				text = StyleAccent + styleBold + text + styleBoldOff + StyleFgOff
			}
		}
		if marks {
			mark := "  "
			if e.mark {
				mark = StyleAccent + "●" + StyleFgOff + " "
			}
			text = mark + text
		}
		if e.detail != "" && descW > 0 {
			text += spaces(menuGap) + desc + truncate(e.detail, descW)
		}
		if rightW > 0 && e.right != "" {
			text += spaces(l.content-displayWidth(text)-displayWidth(e.right)) + desc + e.right
		}
		arrow := ""
		switch {
		case i == len(es)-1 && below:
			arrow = "↓"
		case i == 0 && above:
			arrow = "↑"
		}
		lines = append(lines, l.row(text, sel, arrow))
	}
	return lines
}

// scrollWindow moves top so that sel is among the vis rows from top, and
// keeps the window inside the n rows.
func scrollWindow(sel, top, n, vis int) int {
	if sel < top {
		top = sel
	}
	if sel >= top+vis {
		top = sel - vis + 1
	}
	return max(0, min(top, n-vis))
}
