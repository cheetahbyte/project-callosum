package tui

import "testing"

func TestEditorSubmitTrimsTrailingBlankLines(t *testing.T) {
	cases := map[string]string{
		"first\nsecond\n":      "first\nsecond",
		"first\n\n  \n\t\n":    "first",
		"first\n\nlast  \n \n": "first\n\nlast  ",
		"a\nb":                 "a\nb",
		"\n\nlead\n":           "\n\nlead",
	}
	for in, want := range cases {
		e := NewEditor(nil)
		e.Handle(Key{Paste: in})
		got, ok := e.Handle(Key{Name: "enter"})
		if !ok || got != want {
			t.Errorf("submit of %q = %q, %v, want %q", in, got, ok, want)
		}
	}
}

func TestEditorEnterKeys(t *testing.T) {
	for _, k := range []Key{{Name: "enter"}, {Name: "enter", Alt: true}} {
		e := NewEditor(nil)
		e.Handle(Key{Paste: "hello"})
		if got, ok := e.Handle(k); !ok || got != "hello" || e.Text() != "" {
			t.Errorf("%+v: submitted %q, %v; buffer %q", k, got, ok, e.Text())
		}
		if _, ok := e.Handle(k); ok {
			t.Errorf("%+v: an empty buffer submitted", k)
		}
	}
	for _, k := range []Key{{Name: "shift+enter"}, {Name: "ctrl+j"}} {
		e := NewEditor(nil)
		e.Handle(Key{Paste: "a"})
		if _, ok := e.Handle(k); ok || e.Text() != "a\n" {
			t.Errorf("%+v: buffer %q, want a newline", k, e.Text())
		}
	}
	e := NewEditor(nil)
	e.Handle(Key{Paste: `a\`})
	if _, ok := e.Handle(Key{Name: "enter"}); ok || e.Text() != "a\n" {
		t.Errorf("backslash then enter: buffer %q", e.Text())
	}
}
