package tui

import "testing"

func TestTruncateAtCellBoundary(t *testing.T) {
	for _, c := range []struct {
		text  string
		width int
		want  string
	}{
		{"a e\u0301x", 3, "a …"},
		{"a e\u0301xy", 4, "a e\u0301…"},
		{"a #\ufe0f\u20e3", 4, "a #\ufe0f\u20e3"},
		{"a \U0001f469\u200d\U0001f4bbx", 4, "a …"},
		{"abc", 3, "abc"},
		{"abc", 2, "a…"},
		{"abc", 0, ""},
		{"abc\x1b", 8, `abc\x1b`},
	} {
		if got := Truncate(c.text, c.width); got != c.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", c.text, c.width, got, c.want)
		}
	}
}
