package tui

import (
	"slices"
	"strings"
)

func (m *Markdown) pipeText(lines []string) []string {
	trimmed := make([]string, len(lines))
	for i, l := range lines {
		trimmed[i] = strings.TrimSpace(l)
	}
	p := paragraph{text: []byte(strings.Join(trimmed, "\n"))}
	return m.renderPara(&p, "", "")
}

type align int

const (
	alignLeft align = iota
	alignRight
	alignCenter
)

func (m *Markdown) endTable(out []string) []string {
	if len(m.table) == 0 {
		return out
	}
	lines := m.table
	m.table = nil
	return m.emit(out, m.renderTable(lines)...)
}

// renderTable renders held lines that start with a pipe: as a table when the
// second line is a delimiter row, otherwise as text with the line breaks
// kept.
func (m *Markdown) renderTable(lines []string) []string { //nolint:gocognit // legacy state machine kept intact
	if len(lines) < 2 {
		return m.pipeText(lines)
	}
	aligns, ok := delimiterRow(lines[1])
	if !ok {
		return m.pipeText(lines)
	}
	rows := [][]string{splitCells(lines[0])}
	for _, l := range lines[2:] {
		rows = append(rows, splitCells(l))
	}
	cols := len(aligns)
	widths := make([]int, cols)
	cells := make([][]string, len(rows))
	for i, r := range rows {
		cells[i] = make([]string, cols)
		for j := range cols {
			if j < len(r) {
				cells[i][j] = m.inline(r[j])
			}
			widths[j] = max(widths[j], displayWidth(cells[i][j]))
		}
	}
	total := 3 * (cols - 1)
	minimum := total
	for _, w := range widths {
		total += w
		minimum += min(w, minTableColumn)
	}
	if m.width > 0 && total > m.width {
		if minimum > m.width {
			return m.tableRecords(cells)
		}
		widths = shrinkColumns(widths, m.width-3*(cols-1))
	}
	sep := " " + styleDim + "│" + styleDimOff + " "
	var out []string
	for i, r := range cells {
		wrapped := make([][]string, cols)
		height := 1
		for j, c := range r {
			if i == 0 {
				c = styleBold + c + styleBoldOff
			}
			wrapped[j] = []string{c}
			if displayWidth(c) > widths[j] {
				wrapped[j] = wrapWords(c, widths[j], "", "")
			}
			height = max(height, len(wrapped[j]))
		}
		for k := range height {
			var b strings.Builder
			for j := range cols {
				if j > 0 {
					b.WriteString(sep)
				}
				c := ""
				if k < len(wrapped[j]) {
					c = wrapped[j][k]
				}
				gap := widths[j] - displayWidth(c)
				left := 0
				switch aligns[j] {
				case alignRight:
					left = gap
				case alignCenter:
					left = gap / 2
				case alignLeft:
					// alignLeft leaves the cell text at the start.
				}
				b.WriteString(spaces(left))
				b.WriteString(c)
				if j < cols-1 {
					b.WriteString(spaces(gap - left))
				}
			}
			out = append(out, b.String())
		}
		if i == 0 {
			var d strings.Builder
			d.WriteString(styleDim)
			for j, w := range widths {
				if j > 0 {
					d.WriteString("─┼─")
				}
				d.WriteString(strings.Repeat("─", w))
			}
			d.WriteString(styleDimOff)
			out = append(out, d.String())
		}
	}
	return out
}

// minTableColumn is the narrowest a column is shrunk to; below that a table
// is shown as records.
const minTableColumn = 4

// shrinkColumns gives columns that fit an equal share their natural width and
// splits what is left evenly among the wider ones, earlier columns first.
func shrinkColumns(natural []int, avail int) []int { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	out := slices.Clone(natural)
	fixed := make([]bool, len(natural))
	for {
		free, left := 0, avail
		for j, w := range out {
			if fixed[j] {
				left -= w
			} else {
				free++
			}
		}
		if free == 0 {
			return out
		}
		share, extra := left/free, left%free
		changed := false
		for j, w := range natural {
			if !fixed[j] && w <= share {
				fixed[j], out[j], changed = true, w, true
			}
		}
		if changed {
			continue
		}
		for j := range out {
			if fixed[j] {
				continue
			}
			out[j] = share
			if extra > 0 {
				out[j]++
				extra--
			}
		}
		return out
	}
}

// tableRecords renders a table too narrow for a grid as one "header: value"
// line per cell, with a blank line between records.
func (m *Markdown) tableRecords(cells [][]string) []string {
	var out []string
	head := cells[0]
	cont := spaces(min(2, max(m.width-1, 0)))
	if len(cells) == 1 {
		return wrapWords(styleBold+strings.Join(head, " | ")+styleBoldOff, m.width, "", cont)
	}
	for i, r := range cells[1:] {
		if i > 0 {
			out = append(out, "")
		}
		for j, c := range r {
			out = append(out, wrapWords(styleBold+head[j]+styleBoldOff+": "+c, m.width, "", cont)...)
		}
	}
	return out
}

func delimiterRow(s string) ([]align, bool) {
	cells := splitCells(s)
	if len(cells) == 0 {
		return nil, false
	}
	aligns := make([]align, len(cells))
	for i, c := range cells {
		left, right := strings.HasPrefix(c, ":"), strings.HasSuffix(c, ":")
		core := strings.Trim(c, ":")
		if core == "" || strings.Trim(core, "-") != "" {
			return nil, false
		}
		switch {
		case left && right:
			aligns[i] = alignCenter
		case right:
			aligns[i] = alignRight
		}
	}
	return aligns, true
}

func splitCells(s string) []string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	var b strings.Builder
	code := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && s[i+1] == '|':
			b.WriteString(`\|`)
			i++
		case c == '`':
			code = !code
			b.WriteByte(c)
		case c == '|' && !code:
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(c)
		}
	}
	return append(cells, strings.TrimSpace(b.String()))
}
