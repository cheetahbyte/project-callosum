package tui

import (
	"fmt"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
)

const (
	choiceTypeLabel = "Type something."

	choicePickHint   = "Answer with Enter, or type…"
	choiceAnswerHint = "Type your answer…"
	choiceFreeRow    = "Answer below, or press Enter to skip"
	choiceNoteMark   = "↳ "
)

// Choice is one question shown inline: choices to move over and answer, and
// a row that starts a typed answer. The question sits in the panel's top
// edge; typed answers and notes are written in the input box below it, which
// PromptBox draws. Moving to another question of a sequence takes what was
// picked, typed and noted along, so that it is there on return.
type Choice struct {
	p      core.Prompt
	sel    int
	top    int
	on     []bool
	notes  []string
	typing bool
	noting bool
	ed     *Editor
	note   *Editor
}

// NewChoice builds an interactive choice widget for p.
func NewChoice(p core.Prompt) *Choice { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	c := &Choice{p: p, on: make([]bool, len(p.Choices)), notes: make([]string, len(p.Choices)),
		ed: NewEditor(LoadHistory("")), note: NewEditor(nil)}
	c.typing = len(p.Choices) == 0
	if r := p.Prev; r != nil {
		for i, n := range r.Notes {
			if i >= 0 && i < len(c.notes) {
				c.notes[i] = n
			}
		}
		for _, i := range r.Selected {
			if i >= 0 && i < len(c.on) && (p.Multi || !c.anyOn()) {
				c.on[i] = true
			}
		}
		if s := c.selected(); len(s) > 0 && !p.Multi {
			c.sel = s[0]
		}
		if r.Text != "" {
			c.ed.SetText(r.Text)
			if !c.anyOn() {
				c.sel = c.typeRow()
			}
		}
	}
	return c
}

func (c *Choice) rowCount() int { return len(c.p.Choices) + 1 }

func (c *Choice) typeRow() int { return len(c.p.Choices) }

// Question is the text of the question asked.
func (c *Choice) Question() string { return c.p.Question }

func (c *Choice) anyOn() bool {
	for _, on := range c.on {
		if on {
			return true
		}
	}
	return false
}

func (c *Choice) selected() []int {
	var out []int
	for i, on := range c.on {
		if on {
			out = append(out, i)
		}
	}
	return out
}

// draft is everything the user has picked, typed and noted so far, whether
// or not it makes an answer.
func (c *Choice) draft() core.Reply {
	r := core.Reply{Selected: c.selected(), Text: strings.TrimSpace(c.ed.Text())}
	for i, n := range c.notes {
		if n != "" {
			if r.Notes == nil {
				r.Notes = map[int]string{}
			}
			r.Notes[i] = n
		}
	}
	return r
}

// answer is the answer the current state makes, if any: the typed text while
// it is being written, else the picked choices, else the typed text.
func (c *Choice) answer() (core.Reply, bool) {
	text := strings.TrimSpace(c.ed.Text())
	switch {
	case c.typing && text != "":
		return core.Reply{Text: text}, true
	case c.anyOn():
		return c.reply(c.selected()), true
	case text != "":
		return core.Reply{Text: text}, true
	}
	return core.Reply{}, false
}

// reply is the answer that picks sel, with the notes of the picked choices.
func (c *Choice) reply(sel []int) core.Reply {
	r := core.Reply{Selected: sel}
	for _, i := range sel {
		if c.notes[i] != "" {
			if r.Notes == nil {
				r.Notes = map[int]string{}
			}
			r.Notes[i] = c.notes[i]
		}
	}
	return r
}

// Handle applies one key. done with err == nil carries the answer; done with
// core.ErrDismissed means the user pressed Esc outside text entry.
func (c *Choice) Handle(k Key) (r core.Reply, done bool, err error) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	switch {
	case c.noting:
		return c.handleNote(k)
	case c.typing:
		return c.handleTyping(k)
	}
	onChoice := c.sel < len(c.p.Choices)
	switch {
	case (k.Rune == 'n' || k.Rune == 'N') && !k.Alt && onChoice:
		c.noting = true
		c.note.SetText(c.notes[c.sel])
	case k.Rune != 0 && k.Rune != ' ' && !k.Alt:
		c.sel, c.typing = c.typeRow(), true
		return c.handleTyping(k)
	case k.Name == "up" || k.Name == "ctrl+p" || k.Name == "shift+tab":
		if c.sel > 0 {
			c.sel--
		}
	case k.Name == "down" || k.Name == "ctrl+n" || k.Name == "tab":
		if c.sel < c.rowCount()-1 {
			c.sel++
		}
	case k.Name == "esc":
		return core.Reply{}, true, core.ErrDismissed
	case k.Name == "left" && c.p.Back:
		return c.draft(), true, core.ErrBack
	case k.Name == "right" && c.p.Steps > 1:
		if r, ok := c.answer(); ok {
			return r, true, nil
		}
	case k.Rune == ' ' && !k.Alt:
		if c.p.Multi && onChoice {
			c.on[c.sel] = !c.on[c.sel]
		}
	case k.Name == "enter":
		switch {
		case c.sel == c.typeRow():
			c.typing = true
		case !c.p.Multi:
			return c.pick(c.sel), true, nil
		case !c.anyOn():
			c.on[c.sel] = true
			fallthrough
		default:
			return c.reply(c.selected()), true, nil
		}
	}
	return core.Reply{}, false, nil
}

// pick answers a single-choice question with choice i.
func (c *Choice) pick(i int) core.Reply {
	clear(c.on)
	c.on[i] = true
	return c.reply([]int{i})
}

// handleNote edits the note on the current choice. Enter keeps it: for a
// single-choice question it also answers with that choice, for a multiple
// choice one it marks the choice. Esc drops the edit.
func (c *Choice) handleNote(k Key) (core.Reply, bool, error) {
	switch {
	case k.Name == "esc":
		c.noting = false
		return core.Reply{}, false, nil
	case k.Name == "enter" && !k.Alt:
		c.noting = false
		c.notes[c.sel] = strings.TrimSpace(c.note.Text())
		if !c.p.Multi {
			return c.pick(c.sel), true, nil
		}
		if c.notes[c.sel] != "" {
			c.on[c.sel] = true
		}
		return core.Reply{}, false, nil
	case k.Name == "enter":
		k = Key{Name: "ctrl+j"}
	}
	c.note.Handle(k)
	return core.Reply{}, false, nil
}

func (c *Choice) handleTyping(k Key) (core.Reply, bool, error) {
	if k.Name == "esc" {
		if len(c.p.Choices) == 0 {
			return core.Reply{}, true, core.ErrDismissed
		}
		c.typing = false
		return core.Reply{}, false, nil
	}
	// A free-text-only question has no rows to step back to; ← at the
	// start of the text goes to the previous question instead.
	if k.Name == "left" && c.p.Back && len(c.p.Choices) == 0 && c.ed.Cursor() == 0 {
		return c.draft(), true, core.ErrBack
	}
	if k.Name == "enter" && k.Alt {
		k = Key{Name: "ctrl+j"}
	}
	text, ok := c.ed.Handle(k)
	if ok {
		return core.Reply{Text: strings.TrimSpace(text)}, true, nil
	}
	if k.Name == "enter" && !k.Alt && len(c.p.Choices) == 0 && strings.TrimSpace(c.ed.Text()) == "" {
		return core.Reply{}, true, nil
	}
	return core.Reply{}, false, nil
}

// PromptBox draws the input box while the question is open: the typed
// answer, or the note being written, or a hint while neither is.
func (c *Choice) PromptBox(width, minRows int) (lines []string, row, col int) {
	switch {
	case c.noting:
		return c.note.renderBox(width, minRows, "Note on "+escapeAll(c.p.Choices[c.sel].Label)+"…")
	case c.typing:
		return c.ed.renderBox(width, minRows, choiceAnswerHint)
	}
	return NewEditor(nil).renderBox(width, minRows, choicePickHint)
}

func (c *Choice) rowText(i int) string {
	if i < len(c.p.Choices) {
		ch := c.p.Choices[i]
		s := escapeAll(ch.Label)
		if c.p.Multi {
			mark := "[ ] "
			if c.on[i] {
				mark = "[x] "
			}
			s = mark + s
		}
		return s
	}
	return choiceTypeLabel
}

// noteText is the note shown under choice i: the one being written while it
// is, else the one kept.
func (c *Choice) noteText(i int) string {
	if c.noting && i == c.sel {
		return c.note.Text()
	}
	return c.notes[i]
}

// PanelTitle is the text of the panel's top edge for a panel width cells
// wide: a yellow ?, the question, and the header with the progress, dim.
// The header stands in for a question that does not fit on one line.
func (c *Choice) PanelTitle(width int) string {
	q, fits := c.edgeQuestion(width)
	if !fits {
		q = strings.TrimSpace(c.p.Header)
	}
	s := StyleWarn + styleBold + "?" + styleReset
	if q != "" {
		s += " " + styleBold + escapeAll(q) + styleBoldOff
	}
	if fits {
		if note := c.titleNote(); note != "" {
			s += "  " + styleDim + note + styleDimOff
		}
	} else if note := c.progress(); note != "" {
		s += "  " + styleDim + note + styleDimOff
	}
	return s
}

// edgeQuestion is the question, and whether it fits on the top edge of a
// panel width cells wide next to its header.
func (c *Choice) edgeQuestion(width int) (string, bool) {
	q := strings.TrimSpace(Sanitize(c.p.Question))
	if q == "" || strings.Contains(q, "\n") {
		return q, q == ""
	}
	room := width - 6 - 2 - displayWidth(c.titleNote())
	return q, displayWidth(q) <= room
}

// titleNote is the header and the progress, as the top edge shows them
// after the question.
func (c *Choice) titleNote() string {
	h := strings.TrimSpace(escapeAll(c.p.Header))
	if p := c.progress(); p != "" {
		if h != "" {
			return h + " " + p
		}
		return p
	}
	return h
}

// progress is the count of questions, flanked by ← when the user can go
// back and → when what is picked or typed makes an answer to go on with.
func (c *Choice) progress() string {
	var notes []string
	if c.p.Back {
		notes = append(notes, "←")
	}
	if c.p.Steps > 1 {
		notes = append(notes, fmt.Sprintf("%d/%d", c.p.Step, c.p.Steps))
	}
	if _, ok := c.answer(); ok && c.p.Steps > 1 && len(c.p.Choices) > 0 {
		notes = append(notes, "→")
	}
	return strings.Join(notes, " ")
}

// RenderMenu draws the rows of the question's panel, at most maxRows: the
// question when it is too long for the top edge, then the choices, each with
// its note under it, then the Type something. row. Rows scroll so
// that the current one is visible.
func (c *Choice) RenderMenu(width, maxRows int) []string {
	l := newPanelLayout(max(1, width))
	maxRows = max(1, maxRows)
	var head []string
	if q, fits := c.edgeQuestion(width); !fits {
		for _, line := range strings.Split(q, "\n") {
			for _, w := range wrapWords(line, l.content, "", "") {
				head = append(head, l.row(w, false, ""))
			}
		}
	}
	if len(c.p.Choices) == 0 {
		return lastRows(append(head, l.text(styleDim+choiceFreeRow+styleDimOff)), maxRows)
	}
	n := c.rowCount()
	if need := min(n, 3); maxRows-len(head) < need {
		head = head[:max(0, maxRows-need)]
	}
	avail := max(1, maxRows-len(head))
	for i := range c.p.Choices {
		if c.noteText(i) != "" && avail > 3 {
			avail--
		}
	}
	avail = min(avail, n)
	c.top = scrollWindow(c.sel, c.top, n, avail)
	es := make([]panelEntry, 0, avail)
	for i := c.top; i < c.top+avail; i++ {
		es = append(es, c.entry(i))
	}
	out := head
	for j, row := range l.entries(es, c.sel-c.top, c.top > 0, c.top+avail < n, false) {
		out = append(out, row)
		if i := c.top + j; i < len(c.p.Choices) {
			out = append(out, c.noteRows(l, i)...)
		}
	}
	return lastRows(out, maxRows)
}

// noteRows is the note under choice i, indented under its label text, with the
// cursor while it is being written.
func (c *Choice) noteRows(l panelLayout, i int) []string {
	text := c.noteText(i)
	editing := c.noting && i == c.sel
	if text == "" && !editing {
		return nil
	}
	lead := "  "
	if c.p.Multi {
		lead = "    "
	}
	s := StyleWarn + choiceNoteMark + escapeAll(strings.ReplaceAll(text, "\n", " ")) + StyleFgOff
	return []string{l.text(lead + s)}
}

func (c *Choice) entry(i int) panelEntry {
	e := panelEntry{label: c.rowText(i)}
	if i < len(c.p.Choices) {
		e.detail = escapeAll(c.p.Choices[i].Description)
	}
	return e
}

func lastRows(lines []string, n int) []string {
	if len(lines) > n {
		return lines[len(lines)-n:]
	}
	return lines
}
