package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDrawnIconsAlignLikeSymbols(t *testing.T) {
	w := ui.NewTester(func() {
		ui.Column().Style(s.Width(200), s.Height(200), s.Align(s.Start)).Children(func() {
			sfIcon(iconTerminal, colText).Label("symbol").Style(square(16))
			sfIcon(iconChanges, colText).Label("drawn").Style(square(16))
		})
	}, 200, 200)
	symbol, _ := w.Find("symbol")
	drawn, ok := w.Find("drawn")
	if !ok || symbol.X != drawn.X || symbol.W != drawn.W {
		t.Errorf("symbol at %+v, drawn icon at %+v", symbol, drawn)
	}
}
