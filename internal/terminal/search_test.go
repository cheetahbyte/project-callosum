package terminal

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTranscriptSearchNewestFirstAndPaletteNavigation(t *testing.T) {
	var tr transcript
	tr.add("First hello\nother")
	tr.add("Second HELLO")
	items := tr.search("hello")
	if len(items) != 2 || items[0].label != "Second HELLO" || items[1].label != "First hello" {
		t.Fatalf("matches: %#v", items)
	}
	p := newPalette(items)
	p.move(1)
	if item, ok := p.current(); !ok || item.label != "First hello" {
		t.Fatalf("selection: %#v %v", item, ok)
	}
	if got := tr.search("Hello"); len(got) != 0 {
		t.Fatalf("smart-case matches: %#v", got)
	}
	if got := tr.search(""); len(got) != 0 {
		t.Fatalf("empty query matches: %#v", got)
	}
}

func TestTranscriptSearchBoundedSafeUnicode(t *testing.T) {
	var tr transcript
	for i := 0; i < transcriptMaxLines+2; i++ {
		tr.add("needle")
	}
	if got := tr.search("needle"); len(got) != transcriptMaxResults {
		t.Fatalf("matches = %d", len(got))
	}
	tr.add(strings.Repeat("界", transcriptMaxLineRunes) + "needle\x1b]0;bad\a")
	items := tr.search("needle")
	if len(items) == 0 || !utf8.ValidString(items[0].label) || strings.ContainsAny(items[0].label, "\x1b\a\n\r") {
		t.Fatalf("unsafe snippet: %#v", items)
	}
	if len([]rune(items[0].label)) > transcriptMaxSnippetRunes {
		t.Fatalf("unbounded snippet: %q", items[0].label)
	}
}
