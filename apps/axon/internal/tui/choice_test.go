package tui

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func ck(name string) Key { return Key{Name: name} }
func cr(r rune) Key      { return Key{Rune: r} }

func twoChoices(multi bool) core.Prompt {
	return core.Prompt{Header: "Pick", Question: "Which one?", Multi: multi,
		Choices: []core.Choice{{Label: "A", Description: "first"}, {Label: "B", Description: "second"}, {Label: "C"}}}
}

func feed(t *testing.T, c *Choice, keys ...Key) (core.Reply, bool, error) {
	t.Helper()
	for i, k := range keys {
		r, done, err := c.Handle(k)
		if done {
			if i != len(keys)-1 {
				t.Fatalf("done after key %d of %d", i+1, len(keys))
			}
			return r, done, err
		}
	}
	return core.Reply{}, false, nil
}

func TestChoiceSingleAnswersWithIndex(t *testing.T) {
	r, done, err := feed(t, NewChoice(twoChoices(false)), ck("down"), ck("enter"))
	if !done || err != nil || !reflect.DeepEqual(r, core.Reply{Selected: []int{1}}) {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
}

func TestChoiceMultiSpaceTogglesEnterAnswers(t *testing.T) {
	c := NewChoice(twoChoices(true))
	r, done, err := feed(t, c, cr(' '), ck("down"), cr(' '), cr(' '), ck("down"), cr(' '), ck("up"), ck("enter"))
	if !done || err != nil || !reflect.DeepEqual(r, core.Reply{Selected: []int{0, 2}}) {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
}

func TestChoiceMultiEnterWithNothingTickedPicksTheRow(t *testing.T) {
	r, done, err := feed(t, NewChoice(twoChoices(true)), ck("down"), ck("enter"))
	if !done || err != nil || !reflect.DeepEqual(r, core.Reply{Selected: []int{1}}) {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
}

func TestChoiceTypedAnswer(t *testing.T) {
	c := NewChoice(twoChoices(false))
	r, done, err := feed(t, c, ck("down"), ck("down"), ck("down"), ck("enter"), cr(' '), cr('h'), cr('i'), cr(' '), ck("enter"))
	if !done || err != nil || r.Text != "hi" || r.Selected != nil {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
}

func TestChoiceEmptyTypedAnswerIsIgnored(t *testing.T) {
	c := NewChoice(twoChoices(false))
	if _, done, _ := feed(t, c, ck("down"), ck("down"), ck("down"), ck("enter"), cr(' '), ck("enter")); done {
		t.Fatal("blank text answered")
	}
}

func TestChoiceEscInTextReturnsToRows(t *testing.T) {
	c := NewChoice(twoChoices(false))
	if _, done, _ := feed(t, c, ck("down"), ck("down"), ck("down"), ck("enter"), cr('x'), ck("esc")); done {
		t.Fatal("Esc in text entry ended the prompt")
	}
	_, done, err := c.Handle(ck("esc"))
	if !done || !errors.Is(err, core.ErrDismissed) {
		t.Fatalf("Esc on rows: %v %v", done, err)
	}
}

func TestChoiceFreeTextPrompt(t *testing.T) {
	p := core.Prompt{Header: "Notes", Question: "Anything else?"}
	r, done, err := feed(t, NewChoice(p), ck("enter"))
	if !done || err != nil || !reflect.DeepEqual(r, core.Reply{}) {
		t.Fatalf("empty: %+v %v %v", r, done, err)
	}
	r, done, err = feed(t, NewChoice(p), cr('o'), cr('k'), ck("enter"))
	if !done || err != nil || r.Text != "ok" {
		t.Fatalf("typed: %+v %v %v", r, done, err)
	}
	_, done, err = NewChoice(p).Handle(ck("esc"))
	if !done || !errors.Is(err, core.ErrDismissed) {
		t.Fatalf("esc: %v %v", done, err)
	}
}

func panelPlain(rows []string) []string {
	out := plainAll(rows)
	for i, r := range out {
		r = strings.Replace(r, panelMarker, " ", 1)
		r = strings.TrimRight(strings.TrimSuffix(strings.TrimRight(r, " "), "│"), " ")
		r = strings.TrimPrefix(r, "│")
		out[i] = strings.TrimPrefix(r, "   ")
	}
	return out
}

func selectedRows(rows []string) []int {
	var out []int
	for i, r := range rows {
		if strings.Contains(r, wantSelect) {
			out = append(out, i)
		}
	}
	return out
}

func TestChoiceRenderRows(t *testing.T) {
	c := NewChoice(twoChoices(true))
	_, _, _ = c.Handle(cr(' '))
	rows := c.RenderMenu(60, 10)
	got := panelPlain(rows)
	want := []string{"[x] A" + spaces(13) + "first", "[ ] B" + spaces(13) + "second", "[ ] C", "Type something."}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if sel := selectedRows(rows); !reflect.DeepEqual(sel, []int{0}) {
		t.Fatalf("selected rows %v", sel)
	}
}

func TestChoiceTitleCarriesQuestionAndHeader(t *testing.T) {
	title := NewChoice(twoChoices(false)).PanelTitle(60)
	if got := plain(title); got != "? Which one?  Pick" {
		t.Fatalf("title %q", got)
	}
	if !strings.Contains(title, styleBold+"Which one?") {
		t.Errorf("question is not bold: %q", title)
	}
	edge := newPanelLayout(60).titledTop(title)
	if displayWidth(edge) != 60 || !strings.HasPrefix(plain(edge), "╭─ ? Which one?  Pick ─") || !strings.HasSuffix(plain(edge), "─╮") {
		t.Fatalf("edge %q is %d cells", plain(edge), displayWidth(edge))
	}
}

func TestChoiceLongQuestionMovesIntoRows(t *testing.T) {
	p := twoChoices(false)
	p.Question = strings.Repeat("word ", 20)
	c := NewChoice(p)
	if got := plain(c.PanelTitle(60)); got != "? Pick" {
		t.Fatalf("title %q, want the header in place of the question", got)
	}
	got := panelPlain(c.RenderMenu(60, 20))
	if !strings.HasPrefix(got[0], "word word") || got[len(got)-1] != "Type something." {
		t.Fatalf("rows %q", got)
	}
}

func TestChoiceRenderSingleHasNoDoneRow(t *testing.T) {
	rows := NewChoice(twoChoices(false)).RenderMenu(60, 10)
	got := panelPlain(rows)
	if got[len(got)-1] != "Type something." || !strings.HasPrefix(got[0], "A  ") || len(got) != 4 {
		t.Fatalf("got %q", got)
	}
}

func TestChoiceRenderWrapsQuestionInsideColumn(t *testing.T) {
	c := NewChoice(core.Prompt{Question: strings.Repeat("word ", 30), Choices: []core.Choice{{Label: "a"}}})
	rows := c.RenderMenu(40, 20)
	if len(rows) < 6 {
		t.Fatalf("question not wrapped: %q", panelPlain(rows))
	}
	for _, r := range rows {
		if displayWidth(r) != 40 {
			t.Errorf("row %q is %d cells", r, displayWidth(r))
		}
	}
}

func TestChoiceRenderFitsAndScrolls(t *testing.T) {
	p := core.Prompt{Header: "H", Question: strings.Repeat("word ", 30), Multi: true}
	for i := 0; i < 4; i++ {
		p.Choices = append(p.Choices, core.Choice{Label: strings.Repeat("宽", 30), Description: "d"})
	}
	c := NewChoice(p)
	for i := 0; i < 5; i++ {
		_, _, _ = c.Handle(ck("down"))
	}
	rows := c.RenderMenu(40, 8)
	if len(rows) > 8 {
		t.Fatalf("%d lines for 8 rows", len(rows))
	}
	for _, l := range rows {
		if w := displayWidth(l); w > 40 {
			t.Fatalf("line of width %d: %q", w, l)
		}
	}
	if len(selectedRows(rows)) != 1 {
		t.Fatalf("selected row scrolled out: %q", panelPlain(rows))
	}
	if tiny := c.RenderMenu(40, 3); len(tiny) > 3 {
		t.Fatalf("%d lines for 3 rows", len(tiny))
	}
}

func TestChoiceRenderTallQuestionScrollsOptions(t *testing.T) {
	p := core.Prompt{Header: "H", Question: "Q1\nQ2\nQ3\nQ4"}
	for i := 0; i < 12; i++ {
		p.Choices = append(p.Choices, core.Choice{Label: fmt.Sprintf("opt%02d", i)})
	}
	c := NewChoice(p)
	rows := c.RenderMenu(60, 9)
	if len(rows) != 9 || strings.Contains(strings.Join(panelPlain(rows), "\n"), "opt05") {
		t.Fatalf("rows %q", panelPlain(rows))
	}
	if !strings.HasSuffix(plain(rows[8]), "↓") && !strings.Contains(plain(rows[8]), "↓") {
		t.Errorf("no down marker: %q", plain(rows[8]))
	}
	for i := 0; i < 12; i++ {
		_, _, _ = c.Handle(ck("down"))
	}
	rows = c.RenderMenu(60, 9)
	got := strings.Join(panelPlain(rows), "\n")
	if !strings.Contains(got, "Type something.") || len(selectedRows(rows)) != 1 || !strings.Contains(plain(rows[4]), "↑") {
		t.Fatalf("rows %q", panelPlain(rows))
	}
	if rows := c.RenderMenu(60, 100); len(rows) != 4+13 {
		t.Errorf("a tall panel shows everything: %d rows", len(rows))
	}
}

func TestChoiceRenderHasNoBackground(t *testing.T) {
	rows := NewChoice(twoChoices(false)).RenderMenu(60, 10)
	if len(selectedRows(rows)) != 1 {
		t.Fatalf("selected: %q", rows)
	}
	for _, r := range rows {
		if strings.Contains(r, "\x1b[48") || strings.Contains(r, "\x1b[4") {
			t.Errorf("background on a row: %q", r)
		}
	}
}

func TestChoiceRenderTextEntryShowsText(t *testing.T) {
	c := NewChoice(twoChoices(false))
	_, _, _ = feed(t, c, ck("down"), ck("down"), ck("down"), ck("enter"), cr('z'), cr('q'))
	lines, _, _ := c.PromptBox(40, 1)
	if got := plainAll(lines); !strings.Contains(got[1], "zq") {
		t.Fatalf("box %q", got)
	}
	for _, r := range panelPlain(c.RenderMenu(40, 10)) {
		if strings.Contains(r, "zq") {
			t.Fatalf("typed text drawn in the panel: %q", r)
		}
	}
}

func TestChoicePromptBoxHints(t *testing.T) {
	c := NewChoice(twoChoices(false))
	box := func() string { l, _, _ := c.PromptBox(60, 1); return plain(l[1]) }
	if !strings.Contains(box(), choicePickHint) {
		t.Fatalf("idle box %q", box())
	}
	_, _, _ = c.Handle(cr('n'))
	if !strings.Contains(box(), "Note on A…") {
		t.Fatalf("note box %q", box())
	}
}

func TestChoiceRenderNeutralisesControls(t *testing.T) {
	c := NewChoice(core.Prompt{
		Header: "h\x1b[2J", Question: "q\x1b]0;x\x07\nsecond",
		Choices: []core.Choice{{Label: "a\x1b[H\r", Description: "d\x1b[2J"}, {Label: "b"}},
	})
	for _, l := range c.RenderMenu(60, 10) {
		stripped := sgrPattern.ReplaceAllString(l, "")
		if strings.ContainsAny(stripped, "\x1b\x07\r\n") {
			t.Fatalf("control character in %q", l)
		}
	}
}

func TestChoiceTypingOnTypeRowStartsEntry(t *testing.T) {
	r, done, err := feed(t, NewChoice(twoChoices(false)), ck("down"), ck("down"), ck("down"), cr('h'), cr('i'), ck("enter"))
	if !done || err != nil || r.Text != "hi" {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
}

func TestChoiceTypingOnOptionRowStartsEntry(t *testing.T) {
	r, done, err := feed(t, NewChoice(twoChoices(false)), cr('h'), cr('i'), ck("enter"))
	if !done || err != nil || r.Text != "hi" {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
}

func TestChoiceNoteAnswersSingleChoice(t *testing.T) {
	r, done, err := feed(t, NewChoice(twoChoices(false)), ck("down"), cr('n'), cr('o'), cr('k'), ck("enter"))
	want := core.Reply{Selected: []int{1}, Notes: map[int]string{1: "ok"}}
	if !done || err != nil || !reflect.DeepEqual(r, want) {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
}

func TestChoiceNoteMarksMultiChoice(t *testing.T) {
	c := NewChoice(twoChoices(true))
	_, _, _ = feed(t, c, ck("down"), cr('N'), cr('x'), ck("enter"))
	rows := panelPlain(c.RenderMenu(60, 10))
	if rows[1] != "[x] B"+spaces(13)+"second" || rows[2] != "    ↳ x" {
		t.Fatalf("rows %q", rows)
	}
	r, done, _ := feed(t, c, ck("enter"))
	if want := (core.Reply{Selected: []int{1}, Notes: map[int]string{1: "x"}}); !done || !reflect.DeepEqual(r, want) {
		t.Fatalf("got %+v %v", r, done)
	}
}

func TestChoiceEscDropsNoteEdit(t *testing.T) {
	c := NewChoice(twoChoices(false))
	if _, done, _ := feed(t, c, cr('n'), cr('x'), ck("esc")); done {
		t.Fatal("Esc in a note ended the question")
	}
	if r, done, _ := c.Handle(ck("enter")); !done || r.Notes != nil {
		t.Fatalf("got %+v %v", r, done)
	}
}

func TestChoiceNotesOnUnpickedChoicesAreDropped(t *testing.T) {
	c := NewChoice(twoChoices(true))
	_, _, _ = feed(t, c, cr('n'), cr('x'), ck("enter"), cr(' '), ck("down"), cr(' '))
	r, done, _ := feed(t, c, ck("enter"))
	if want := (core.Reply{Selected: []int{1}}); !done || !reflect.DeepEqual(r, want) {
		t.Fatalf("got %+v %v", r, done)
	}
}

func TestChoiceBackOnlyWhenAllowed(t *testing.T) {
	if _, done, _ := NewChoice(twoChoices(false)).Handle(ck("left")); done {
		t.Fatal("left ended the first question")
	}
	p := twoChoices(false)
	p.Back = true
	if _, done, err := NewChoice(p).Handle(ck("left")); !done || !errors.Is(err, core.ErrBack) {
		t.Fatalf("left: %v %v", done, err)
	}
}

func TestChoiceBackCarriesTheDraft(t *testing.T) {
	p := twoChoices(true)
	p.Back, p.Step, p.Steps = true, 2, 2
	c := NewChoice(p)
	r, done, err := feed(t, c, ck("down"), cr(' '), cr('n'), cr('x'), ck("enter"), ck("up"), cr('n'), cr('y'), ck("enter"), cr(' '), cr(' '), ck("left"))
	want := core.Reply{Selected: []int{0, 1}, Notes: map[int]string{0: "y", 1: "x"}}
	if !done || !errors.Is(err, core.ErrBack) || !reflect.DeepEqual(r, want) {
		t.Fatalf("got %+v %v %v", r, done, err)
	}
	p.Prev = &r
	back := NewChoice(p)
	if rows := panelPlain(back.RenderMenu(60, 10)); rows[0] != "[x] A"+spaces(13)+"first" || rows[1] != "    ↳ y" || rows[2] != "[x] B"+spaces(13)+"second" || rows[3] != "    ↳ x" {
		t.Fatalf("restored rows %q", rows)
	}
	_, _, _ = back.Handle(cr(' '))
	if r, done, _ := back.Handle(ck("right")); !done || !reflect.DeepEqual(r, core.Reply{Selected: []int{1}, Notes: map[int]string{1: "x"}}) {
		t.Fatalf("right: %+v %v", r, done)
	}
}

func TestChoiceRightNeedsAnAnswer(t *testing.T) {
	p := twoChoices(true)
	p.Step, p.Steps = 1, 2
	c := NewChoice(p)
	if _, done, _ := c.Handle(ck("right")); done {
		t.Fatal("right went on with nothing picked")
	}
	if strings.Contains(plain(c.PanelTitle(60)), "→") {
		t.Fatalf("title offers → with nothing picked: %q", plain(c.PanelTitle(60)))
	}
	_, _, _ = c.Handle(cr(' '))
	if !strings.Contains(plain(c.PanelTitle(60)), "→") {
		t.Fatalf("title lacks → with a pick: %q", plain(c.PanelTitle(60)))
	}
}

func TestChoiceRestoresPreviousAnswer(t *testing.T) {
	p := twoChoices(false)
	p.Step, p.Steps = 1, 2
	p.Prev = &core.Reply{Selected: []int{2}}
	if r, done, err := feed(t, NewChoice(p), ck("enter")); !done || err != nil || !reflect.DeepEqual(r.Selected, []int{2}) {
		t.Fatalf("single: %+v %v %v", r, done, err)
	}
	if r, done, _ := NewChoice(p).Handle(ck("right")); !done || !reflect.DeepEqual(r.Selected, []int{2}) {
		t.Fatalf("right: %+v %v", r, done)
	}
	m := twoChoices(true)
	m.Prev = &core.Reply{Selected: []int{0, 2}}
	r, done, _ := feed(t, NewChoice(m), ck("enter"))
	if !done || !reflect.DeepEqual(r.Selected, []int{0, 2}) {
		t.Fatalf("multi: %+v %v", r, done)
	}
	p.Prev = &core.Reply{Text: "mine"}
	r, done, _ = feed(t, NewChoice(p), ck("enter"), ck("enter"))
	if !done || r.Text != "mine" {
		t.Fatalf("typed: %+v %v", r, done)
	}
}

func TestChoiceFreeTextBackAtStart(t *testing.T) {
	c := NewChoice(core.Prompt{Question: "Notes?", Back: true})
	if _, done, err := feed(t, c, cr('x'), ck("left"), ck("left")); !done || !errors.Is(err, core.ErrBack) {
		t.Fatalf("got %v %v", done, err)
	}
}

func TestChoiceTitleShowsProgress(t *testing.T) {
	p := twoChoices(false)
	p.Step, p.Steps, p.Back = 2, 4, true
	got := plain(NewChoice(p).PanelTitle(60))
	if !strings.Contains(got, "← 2/4") || strings.Contains(got, "→") {
		t.Fatalf("title without a kept answer:\n%s", got)
	}
	p.Prev = &core.Reply{Selected: []int{0}}
	if got := plain(NewChoice(p).PanelTitle(60)); !strings.Contains(got, "← 2/4 →") {
		t.Fatalf("title with a kept answer:\n%s", got)
	}
	if got := plain(NewChoice(twoChoices(false)).PanelTitle(60)); strings.Contains(got, "/") {
		t.Fatalf("single question shows progress:\n%s", got)
	}
}
