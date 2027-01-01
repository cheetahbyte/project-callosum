package tui

import "strings"

// Segment is one part of the status line. Color is SGR parameters; empty
// means dim. Long, when set, replaces Text if there is room after every
// other segment fits. Note follows Text. Left puts the segment in the left
// group of the line, and Path marks Text as a path whose leading components
// may be replaced by "…" when the line is too narrow.
type Segment struct {
	Name  string
	Text  string
	Long  string
	Color string
	Icon  string
	Note  string
	// Ref is drawn between Text and Note, as a hyperlink to RefURL.
	Ref    string
	RefURL string
	Left   bool
	Path   bool
}

const statusSep = " · "

// statusDropOrder is the order in which the right-hand segments give way
// when the line is too narrow. Segments it does not name go after the last
// of them, then the left-hand ones.
var statusDropOrder = []string{"cache", "mcp", "subagents", "background", "elapsed", "cost", "context", "check", "ro"}

func dropRank(name string) int {
	for i, n := range statusDropOrder {
		if n == name {
			return i
		}
	}
	return len(statusDropOrder)
}

func (s Segment) clean() Segment {
	s.Text = strings.TrimSpace(escapeAll(s.Text))
	s.Long = strings.TrimSpace(escapeAll(s.Long))
	s.Note = strings.TrimSpace(escapeAll(s.Note))
	s.Ref = strings.TrimSpace(escapeAll(s.Ref))
	s.Icon = escapeAll(s.Icon)
	return s
}

func (s Segment) render() string {
	if s.Text == "" {
		return ""
	}
	text := s.Text
	if s.Icon != "" {
		text = s.Icon + " " + text
	}
	if s.Ref != "" {
		text += " " + linkWrap(s.RefURL, s.Ref)
	}
	if s.Note != "" {
		text += " " + s.Note
	}
	if s.Color == "" {
		return styleDim + text + styleReset
	}
	return "\x1b[" + s.Color + "m" + text + styleReset
}

// shorter is the segment with its path one leading component shorter, and
// false when the path has only its last component.
func (s Segment) shorter() (Segment, bool) {
	comps := strings.Split(strings.TrimPrefix(s.Text, "…/"), "/")
	if len(comps) < 2 {
		return s, false
	}
	s.Text = "…/" + strings.Join(comps[1:], "/")
	return s, true
}

func segmentSep(prev, next Segment) string {
	if prev.Name == "workdirPrefix" && next.Name == "cwd" {
		return " "
	}
	return statusSep
}

func statusWidth(segs []Segment) int {
	w := 0
	for i, s := range segs {
		if i > 0 {
			w += displayWidth(segmentSep(segs[i-1], s))
		}
		w += displayWidth(s.render())
	}
	return w
}

// layout joins segs into one row of width cells: the left ones at the left
// edge and the others at the right edge, with at least a separator's width
// between them, or one list at the left when a group is empty. ok is false
// when they do not fit.
func layout(segs []Segment, width int) (line string, ok bool) {
	var l, r []Segment
	for _, s := range segs {
		if s.Left {
			l = append(l, s)
		} else {
			r = append(r, s)
		}
	}
	join := func(group []Segment) string {
		var b strings.Builder
		for i, s := range group {
			if i > 0 {
				b.WriteString(styleDim + segmentSep(group[i-1], s) + styleReset)
			}
			b.WriteString(s.render())
		}
		return b.String()
	}
	if len(l) > 0 && len(r) > 0 {
		gap := width - statusWidth(l) - statusWidth(r)
		if gap < displayWidth(statusSep) {
			return "", false
		}
		return join(l) + spaces(gap) + join(r), true
	}
	if statusWidth(segs) > width {
		return "", false
	}
	return join(segs), true
}

// dropOne removes the segment that gives way first, or reports false when
// only one is left. The right-hand segments go in statusDropOrder, then the
// left-hand ones that are not paths.
func dropOne(segs []Segment) ([]Segment, bool) {
	if len(segs) < 2 {
		return segs, false
	}
	pick := -1
	for i, s := range segs {
		if !s.Left && (pick < 0 || dropRank(s.Name) <= dropRank(segs[pick].Name)) {
			pick = i
		}
	}
	if pick < 0 {
		for i, s := range segs {
			if !s.Path {
				pick = i
				if s.Name == "workdirPrefix" {
					break
				}
			}
		}
	}
	if pick < 0 {
		return segs, false
	}
	return append(append([]Segment(nil), segs[:pick]...), segs[pick+1:]...), true
}

// StatusLine lays out the non-empty segments on one row of width cells, dim
// unless a segment has a color, with a dim separator. Segments that are Left
// go at the left edge and the others at the right edge, with at least a
// separator's width between the groups; when a group is empty they form one
// list at the left. When they do not fit, the right-hand segments are
// dropped in the order of statusDropOrder, then the left-hand ones that are
// not paths, and then a path loses its leading components. A segment that
// alone is too wide is cut. When everything fits without any of that,
// segments with a Long text show it where there is room.
func StatusLine(segments []Segment, width int) string { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	var segs []Segment
	for _, s := range segments {
		if s = s.clean(); s.Text != "" {
			segs = append(segs, s)
		}
	}
	if len(segs) == 0 || width <= 0 {
		return ""
	}
	if line, ok := layout(segs, width); ok {
		for i := range segs {
			if segs[i].Long == "" {
				continue
			}
			try := append([]Segment(nil), segs...)
			try[i].Text = segs[i].Long
			if line2, ok := layout(try, width); ok {
				segs, line = try, line2
			}
		}
		return line
	}
	for {
		next, ok := dropOne(segs)
		if !ok {
			break
		}
		segs = next
		if line, ok := layout(segs, width); ok {
			return line
		}
	}
	for i := range segs {
		for segs[i].Path {
			next, ok := segs[i].shorter()
			if !ok {
				break
			}
			segs[i] = next
			if line, ok := layout(segs, width); ok {
				return line
			}
		}
	}
	return truncate(segs[0].render(), width)
}
