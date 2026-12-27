package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestIconsAlignAtEqualSize(t *testing.T) {
	w := ui.NewTester(func() {
		ui.Column().Style(s.Width(200), s.Height(200), s.Align(s.Start)).Children(func() {
			iconView(iconTerminal, colText).Label("terminal").Style(square(16))
			iconView(iconChanges, colText).Label("changes").Style(square(16))
		})
	}, 200, 200)
	terminal, _ := w.Find("terminal")
	changes, ok := w.Find("changes")
	if !ok || terminal.X != changes.X || terminal.W != changes.W {
		t.Errorf("terminal at %+v, changes icon at %+v", terminal, changes)
	}
}
