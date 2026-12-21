package terminal

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/terminal/lineedit"
)

type editorPanel struct {
	title, command string
	input          *lineedit.Editor
	choices        *palette
	query          string
	loaded         <-chan panelResult
	cancel         context.CancelFunc
	warning        string
}

type panelResult struct {
	entries []PickerEntry
	err     error
}

func (s *Session) openPanel(title string) *editorPanel {
	p := &editorPanel{title: title, input: lineedit.New(), choices: newPalette(nil)}
	p.input.EnableAxonKeys()
	p.input.SetCompletion(func(string) bool { return true })
	s.edit.panel = p
	return p
}

func (s *Session) dismissPanel() {
	if p := s.edit.panel; p != nil && p.cancel != nil {
		p.cancel()
	}
	s.edit.panel = nil
}

func (p *editorPanel) rows() []string {
	rows := []string{"↑/↓ choose · Enter selects · Ctrl-G closes"}
	if p.loaded != nil {
		return append(rows, "Loading…")
	}
	if p.warning != "" {
		rows = append(rows, p.warning)
	}
	if items := p.choices.lines(4); len(items) > 0 {
		return append(rows, items...)
	}
	return append(rows, "No matches")
}

func (s *Session) pickerCommand(ctx context.Context, name string, args []string) bool {
	if name != "/pick" || len(args) != 1 || args[0] != "model" && args[0] != "resume" {
		return false
	}
	text := name + " " + args[0]
	if s.busy() {
		s.unsent(text, "the picker waits until nothing is in flight")
		return true
	}
	source, ok := s.Transport.(PickerSource)
	if !ok {
		s.screen.line("this session does not provide picker data", false)
		return true
	}
	if !s.usable(text) {
		return true
	}
	title, command := "Pick model", "/model"
	if args[0] == "resume" {
		title, command = "Pick conversation", "/resume"
	}
	p := s.openPanel(title)
	load, cancel := context.WithCancel(ctx)
	loaded := make(chan panelResult, 1)
	p.command, p.cancel, p.loaded = command, cancel, loaded
	dir, conversation, choice := s.scope.Dir(), s.conversation, s.Choice
	go func() {
		var r panelResult
		if command == "/model" {
			r.entries, r.err = source.PickerModels(load, dir, conversation, choice)
		} else {
			r.entries, r.err = source.PickerConversations(load, dir)
		}
		loaded <- r
	}()
	return true
}

func (s *Session) finishPanelLoad(r panelResult) {
	p := s.edit.panel
	p.loaded = nil
	p.cancel()
	if r.err != nil {
		p.warning = "Picker data incomplete: " + paletteLine(r.err.Error())
	}
	var items []paletteItem
	for _, e := range r.entries {
		items = append(items, paletteItem{label: e.Label, detail: e.Detail, value: e.Value})
	}
	p.choices = newPalette(items)
	p.choices.filter(p.query)
}

func (s *Session) filterPanel(p *editorPanel, query string) {
	if query == p.query {
		return
	}
	p.query = query
	if p.command == "" {
		p.choices = newPalette(s.screen.transcript.search(query))
	} else {
		p.choices.filter(query)
	}
}

func (s *Session) feedPanel(ctx context.Context, data []byte) bool {
	p := s.edit.panel
	for _, e := range p.input.Feed(data) {
		switch e.Kind {
		case lineedit.Interrupt:
			return s.interrupt()
		case lineedit.Dismiss, lineedit.EOF:
			s.dismissPanel()
			return false
		case lineedit.CompletionUp:
			s.filterPanel(p, e.Text)
			p.choices.move(-1)
		case lineedit.CompletionDown:
			s.filterPanel(p, e.Text)
			p.choices.move(1)
		case lineedit.Complete, lineedit.Submit:
			s.filterPanel(p, e.Text)
			p.input.Set(e.Text)
			if item, ok := p.choices.current(); ok {
				s.selectPanel(ctx, p, item)
				return false
			}
		case lineedit.Search, lineedit.Truncated:
		}
	}
	s.filterPanel(p, p.input.Text())
	return false
}

func (s *Session) selectPanel(ctx context.Context, p *editorPanel, item paletteItem) {
	s.dismissPanel()
	if p.command == "" {
		s.screen.line("match: "+item.value, false)
		return
	}
	s.editorCommand(ctx, p.command+" "+item.value)
}

func (s *Session) panelLoaded() <-chan panelResult {
	if p := s.edit.panel; p != nil {
		return p.loaded
	}
	return nil
}
