package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestFocusedFieldHidesItsHintButNotItsCursor(t *testing.T) {
	a := newApp(t.Context(), nil, &config{})
	c := newChat()
	w := ui.NewTester(func() {
		ui.Current().SetTheme(appTheme(true))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(colCanvas)).Children(func() {
			a.messageField(c, "Do anything", nil).Style(s.Width(300))
			ui.TextInput(ui.NewSignal("")).Label("Elsewhere").Style(s.Width(300))
		})
	}, 320, 120)
	field, ok := w.Find("Message")
	if !ok {
		t.Fatal("no message field")
	}
	// drawn is how wide what the field shows is, in pixels.
	drawn := func() int {
		w.Frame()
		img, left, right := w.Image(), 1<<20, -1
		empty := img.RGBAAt(int(field.X+field.W)-2, int(field.Y+field.H/2))
		for y := int(field.Y); y < int(field.Y+field.H); y++ {
			for x := int(field.X); x < int(field.X+field.W); x++ {
				if img.RGBAAt(x, y) != empty {
					left, right = min(left, x), max(right, x)
				}
			}
		}
		return max(0, right-left+1)
	}
	if width := drawn(); width < 40 {
		t.Fatalf("the hint of an empty field is not shown: %d pixels", width)
	}
	if err := w.Focus("Message"); err != nil {
		t.Fatal(err)
	}
	if width := drawn(); width < 1 || width > 4 {
		t.Errorf("a focused field shows %d pixels, want only its cursor", width)
	}
	if err := w.Focus("Elsewhere"); err != nil {
		t.Fatal(err)
	}
	if width := drawn(); width < 40 {
		t.Errorf("the hint did not come back: %d pixels", width)
	}
}
