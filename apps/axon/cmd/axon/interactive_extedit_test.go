package main

import "testing"

func TestEditorCommand(t *testing.T) {
	cases := []struct {
		visual, editor, want string
	}{
		{"", "", ""},
		{"", "vim", "vim"},
		{"code --wait", "vim", "code --wait"},
		{"  ", "nano", "nano"},
	}
	for _, c := range cases {
		env := map[string]string{"VISUAL": c.visual, "EDITOR": c.editor}
		if got := editorCommand(func(k string) string { return env[k] }); got != c.want {
			t.Errorf("VISUAL=%q EDITOR=%q: got %q, want %q", c.visual, c.editor, got, c.want)
		}
	}
}

func TestEditedText(t *testing.T) {
	cases := map[string]string{
		"":                 "",
		"fix it\n":         "fix it",
		"a\r\nb\r\n":       "a\nb",
		"one\n\ntwo\n\n\n": "one\n\ntwo",
		"  keep spaces  ":  "  keep spaces  ",
	}
	for in, want := range cases {
		if got := editedText([]byte(in)); got != want {
			t.Errorf("editedText(%q) = %q, want %q", in, got, want)
		}
	}
}
