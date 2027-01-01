package tui

import (
	"slices"
	"strings"
	"testing"
)

func TestStreamPreviewPreservesWordWrapping(t *testing.T) {
	for _, tc := range []struct {
		name   string
		width  int
		deltas []string
	}{
		{"drops spaces at a wrap", 8, []string{"abc  ", "def", "  ", "xy"}},
		{"splits a long word", 4, []string{"abc ", "12345", "678", " z"}},
		{"unlimited width", 0, []string{"abc  ", "def", "  "}},
		{"combining mark arrives after ASCII", 4, []string{"ab c", "\xcc", "\x81", "d"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewMarkdown(tc.width)
			m.SetMarks(true)
			var source string
			for _, delta := range tc.deltas {
				m.Write(delta)
				source += delta
				want := MarkContinuations(wrapWords(string(completeUTF8([]byte(source))), tc.width, "", ""))
				if got := m.Pending(); !slices.Equal(got, want) {
					t.Fatalf("preview of %q = %q, want %q", source, got, want)
				}
			}
		})
	}
}

func BenchmarkMarkdownStreamBurst(b *testing.B) {
	for _, tc := range []struct {
		name string
		text string
	}{
		{"prose", "The build passed. The next step is to check the output from the local run.\n"},
		{"styled", "The **build** passed. Check `stdout` for the result: cafe\u0301 and 日本語.\n"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			// Stream 1,000 five-byte deltas, previewing every 16 deltas to
			// represent a burst with coalesced paints.
			source := strings.Repeat(strings.Repeat(tc.text, 6)+"\n", 14)[:5000]
			b.ReportAllocs()
			for b.Loop() {
				m := NewMarkdown(76)
				m.SetMarks(true)
				for i := range 1000 {
					m.Write(source[i*5 : (i+1)*5])
					if (i+1)%16 == 0 || i == 999 {
						m.Pending()
					}
				}
				m.Flush()
			}
		})
	}
}
