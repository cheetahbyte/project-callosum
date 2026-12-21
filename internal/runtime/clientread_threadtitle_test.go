package runtime

import (
	"strings"
	"testing"
)

func TestThreadTitleKeepsOnlyTheFirstUsableLine(t *testing.T) {
	for _, tc := range []struct{ name, prompt, want string }{
		{"blank", "\t\n\u2002\x00", "Untitled conversation"},
		{"unicode whitespace and controls", " \n\tcheck\u2002the\x00logs\r\nignore", "check the logs"},
		{"exact limit", strings.Repeat("界", 80) + "\t\nignore", strings.Repeat("界", 80)},
		{"long line", strings.Repeat("界", 79) + "\tsynthetic " + strings.Repeat("x", 64<<10), strings.Repeat("界", 79) + "…"},
		{"no trailing space before ellipsis", strings.Repeat("a", 78) + " two", strings.Repeat("a", 78) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := threadTitle(tc.prompt); got != tc.want {
				t.Errorf("title = %q, want %q", got, tc.want)
			}
		})
	}
}

func BenchmarkThreadTitleLongFirstLine(b *testing.B) {
	prompt := "Read this table " + strings.Repeat("synthetic ", 6554)
	want := "Read this table " + strings.Repeat("synthetic ", 6) + "syn…"
	b.ReportAllocs()
	for b.Loop() {
		if got := threadTitle(prompt); got != want {
			b.Fatalf("title = %q, want %q", got, want)
		}
	}
}
