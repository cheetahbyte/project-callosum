package tui

import (
	"fmt"
	"strings"
)

// Item is an entry in a picker.
type Item struct {
	Label  string
	Alias  string
	Detail string
	Value  string
	Args   bool
	// Optional marks arguments a command runs without, so Enter runs it.
	Optional bool
	Note     bool
	Right    string
	Mark     bool
}

// Picker is an inline list filtered by typing: a case-insensitive substring
// match on the label.
type Picker struct {
	title   string
	items   []Item
	filter  string
	matches []int
	sel     int
	top     int
	menu    bool
	files   bool
	hint    string
	page    int
	multi   bool
	toggled bool
}

// NewPicker returns a picker with the given title and items.
func NewPicker(title string, items []Item) *Picker {
	p := &Picker{title: title, items: items}
	p.refilter()
	return p
}

// NewMultiPicker returns a picker in which Space marks or unmarks the
// selected item and Enter confirms the marked ones; see Marked. The items'
// Mark fields are the initial marks.
func NewMultiPicker(title string, items []Item) *Picker {
	p := NewPicker(title, items)
	p.multi = true
	return p
}

// Multi reports whether the picker marks several items.
func (p *Picker) Multi() bool { return p.multi }

// Marked lists the marked items in their order.
func (p *Picker) Marked() []Item {
	var out []Item
	for _, it := range p.items {
		if it.Mark {
			out = append(out, it)
		}
	}
	return out
}

// NewMenu returns a completion menu: a list whose filter is set with
// SetFilter instead of typed, and which shows names that start with the
// filter before names that contain it. The leading slash is not matched.
func NewMenu(items []Item) *Picker {
	p := &Picker{items: items, menu: true}
	p.refilter()
	return p
}

// NewFileMenu returns a menu of file paths in the order given: it keeps every
// item, shows each path with its directory dim and shortened to the width,
// and renders an item with Note set as a dim line that cannot be selected.
func NewFileMenu(items []Item) *Picker {
	p := &Picker{items: items, menu: true, files: true}
	p.refilter()
	return p
}

// SetFilter sets the filter of a menu and selects its first match.
func (p *Picker) SetFilter(f string) {
	p.filter = f
	p.refilter()
}

// Move moves the selection by d entries and stops at either end.
func (p *Picker) Move(d int) {
	p.sel = min(max(p.sel+d, 0), max(0, len(p.matches)-1))
}

// Selected is the selected item, if any item matches.
func (p *Picker) Selected() (Item, bool) {
	if len(p.matches) == 0 {
		return Item{}, false
	}
	return p.items[p.matches[p.sel]], true
}

// SelectValue moves the selection to the item with value, when it is shown.
func (p *Picker) SelectValue(value string) {
	for i, m := range p.matches {
		if p.items[m].Value == value {
			p.sel = i
			return
		}
	}
}

// Handle applies one key. Enter returns the selected item, Esc or Ctrl+C
// returns done with a nil item. In a multi picker Space toggles the selected
// item's mark, and Enter with nothing marked or toggled marks the selected
// item first, so that it also works for choosing one.
func (p *Picker) Handle(k Key) (chosen *Item, done bool) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	switch {
	case p.multi && k.Rune == ' ' && !k.Alt:
		if len(p.matches) > 0 {
			it := &p.items[p.matches[p.sel]]
			it.Mark = !it.Mark
			p.toggled = true
		}
	case p.multi && k.Name == "enter":
		if len(p.matches) > 0 && !p.toggled && len(p.Marked()) == 0 {
			p.items[p.matches[p.sel]].Mark = true
		}
		if len(p.matches) > 0 {
			return &p.items[p.matches[p.sel]], true
		}
		return &Item{}, true
	case k.Paste != "":
		line, _, _ := strings.Cut(k.Paste, "\n")
		p.filter += line
		p.refilter()
	case k.Rune != 0 && !k.Alt:
		p.filter += string(k.Rune)
		p.refilter()
	case k.Name == "backspace":
		if cs := clustersOf(p.filter); len(cs) > 0 {
			p.filter = strings.Join(cs[:len(cs)-1], "")
			p.refilter()
		}
	case k.Name == "ctrl+u":
		p.filter = ""
		p.refilter()
	case k.Name == "up" || k.Name == "ctrl+p" || k.Name == "shift+tab":
		if p.sel > 0 {
			p.sel--
		}
	case k.Name == "down" || k.Name == "ctrl+n" || k.Name == "tab":
		if p.sel < len(p.matches)-1 {
			p.sel++
		}
	case k.Name == "pageup":
		p.Move(-p.pageSize())
	case k.Name == "pagedown":
		p.Move(p.pageSize())
	case k.Name == "enter":
		if len(p.matches) > 0 {
			return &p.items[p.matches[p.sel]], true
		}
	case k.Name == "esc" || k.Name == "ctrl+c":
		return nil, true
	}
	return nil, false
}

func (p *Picker) pageSize() int {
	if p.page > 0 {
		return p.page
	}
	return menuEntries
}

// Filter is the text typed so far.
func (p *Picker) Filter() string { return p.filter }

// SetPlaceholder sets the dim text the input box shows while the filter is
// empty.
func (p *Picker) SetPlaceholder(s string) { p.hint = s }

// Placeholder is the text the input box shows while the filter is empty.
func (p *Picker) Placeholder() string {
	if p.hint != "" {
		return p.hint
	}
	return "Filter…"
}

func (p *Picker) refilter() {
	f := strings.ToLower(p.filter)
	p.matches = p.matches[:0]
	if p.files {
		for i := range p.items {
			p.matches = append(p.matches, i)
		}
		p.sel, p.top = 0, 0
		return
	}
	if p.menu {
		f = strings.TrimPrefix(f, "/")
		var rest []int
		for i, it := range p.items {
			name := strings.TrimPrefix(strings.ToLower(it.Label), "/")
			alias := strings.ToLower(it.Alias)
			switch {
			case strings.HasPrefix(name, f) || it.Alias != "" && strings.HasPrefix(alias, f):
				p.matches = append(p.matches, i)
			case strings.Contains(name, f) || it.Alias != "" && strings.Contains(alias, f):
				rest = append(rest, i)
			}
		}
		p.matches = append(p.matches, rest...)
		p.sel, p.top = 0, 0
		return
	}
	for i, it := range p.items {
		if strings.Contains(strings.ToLower(it.Label), f) || it.Alias != "" && strings.Contains(strings.ToLower(it.Alias), f) {
			p.matches = append(p.matches, i)
		}
	}
	p.sel, p.top = 0, 0
}

// menuEntries is the most entries RenderMenu shows at once.
const menuEntries = 10

const menuGap = 3

// RenderMenu returns the picker as a panel of width cells in at most maxRows
// rows, scrolled so that the selection is visible. Rows share the input
// box's text column, with no background: the names in normal weight and
// aligned, the descriptions dim and cut with an ellipsis. The selected row has
// a marker in the gutter, its name in bold accent and its description in the
// normal color. A dim arrow at the right end
// of the first or last row says that more entries lie beyond it. A picker
// that is not a menu starts with a title row.
func (p *Picker) RenderMenu(width, maxRows int) []string {
	l := newPanelLayout(width)
	titled := !p.menu && maxRows >= 2
	rows := maxRows
	if titled {
		rows--
	}
	n := len(p.matches)
	vis := min(n, menuEntries, rows)
	p.page = max(1, vis)
	var lines []string
	if titled {
		note := ""
		if p.filter != "" || n > vis {
			note = fmt.Sprintf("%d/%d", n, len(p.items))
		}
		lines = append(lines, l.title(p.title, note))
	}
	if vis < 1 {
		if n == 0 && rows >= 1 && !p.menu {
			lines = append(lines, l.text(styleDim+"No matches"+styleDimOff))
		}
		return lines
	}
	p.top = scrollWindow(p.sel, p.top, n, vis)
	es := make([]panelEntry, 0, vis)
	for _, m := range p.matches[p.top : p.top+vis] {
		it := p.items[m]
		e := panelEntry{label: escapeAll(it.Label), detail: escapeAll(it.Detail), right: escapeAll(it.Right), mark: it.Mark, note: it.Note}
		if p.files {
			it := it
			e.file = func(w int, sel bool) string { return fileRowText(it, w, sel) }
			e.detail = ""
		}
		es = append(es, e)
	}
	marks := p.multi
	for _, it := range p.items {
		marks = marks || it.Mark
	}
	return append(lines, l.entries(es, p.sel-p.top, p.top > 0, p.top+vis < n, marks)...)
}

// fileRowText is a file row: the directory part dim and the file name plain,
// or bold accent when selected. A row with a detail, such as a subagent, is
// its label and the detail dim after a dash.
func fileRowText(it Item, width int, sel bool) string {
	if it.Detail != "" {
		label := escapeAll(it.Label)
		if sel {
			label = StyleAccent + styleBold + label + styleBoldOff + StyleFgOff
		}
		return truncate(label+styleDim+" — "+escapeAll(it.Detail)+styleDimOff, width)
	}
	path := ShortenPath(escapeAll(it.Label), width)
	if it.Note {
		return styleDim + path + styleDimOff
	}
	dir, file := "", path
	if i := strings.LastIndexByte(strings.TrimSuffix(path, "/"), '/'); i >= 0 {
		dir, file = path[:i+1], path[i+1:]
	}
	if sel {
		return dir + StyleAccent + styleBold + file + styleBoldOff + StyleFgOff
	}
	if dir != "" {
		dir = styleDim + dir + styleDimOff
	}
	return dir + file
}
