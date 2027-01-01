package tui

import (
	"strings"
	"testing"
)

// A call link marks where a click opens a result, but never reaches the
// terminal; a web link on the same row does.
func TestStripCallLinksKeepsOtherLinks(t *testing.T) {
	row := CallLink("call_1", "Bash(ls)") + " see " + linkWrap("https://example.com", "docs")
	spans := rowLinks(row)
	if len(spans) != 2 || spans[0].url != "axon:call/call_1" || spans[0].start != 0 || spans[0].end != 8 {
		t.Fatalf("spans = %+v", spans)
	}
	if id, ok := CallOf(spans[0].url); !ok || id != "call_1" {
		t.Errorf("CallOf = %q %v", id, ok)
	}
	got := stripCallLinks(row)
	if strings.Contains(got, callScheme) || !strings.Contains(got, "https://example.com") {
		t.Errorf("stripped row %q", got)
	}
	if want := "Bash(ls) see " + linkWrap("https://example.com", "docs"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestResultViewPages(t *testing.T) {
	var lines []string
	for i := 1; i <= 30; i++ {
		lines = append(lines, strings.Repeat("x", i%3+1))
	}
	v := NewResultView("Bash(ls)", strings.Join(lines, "\n"))
	rows := v.RenderMenu(60, 11)
	if len(rows) != 11 || !strings.Contains(rows[0], "1–10 of 30") {
		t.Fatalf("first page: %d rows, title %q", len(rows), rows[0])
	}
	v.Page(1)
	if rows = v.RenderMenu(60, 11); !strings.Contains(rows[0], "10–19 of 30") {
		t.Errorf("after a page: %q", rows[0])
	}
	v.End()
	if rows = v.RenderMenu(60, 11); !strings.Contains(rows[0], "21–30 of 30") {
		t.Errorf("at the end: %q", rows[0])
	}
	v.Scroll(-100)
	if rows = v.RenderMenu(60, 11); !strings.Contains(rows[0], "1–10 of 30") {
		t.Errorf("scrolled past the top: %q", rows[0])
	}
	if rows = NewResultView("x", "").RenderMenu(60, 10); !strings.Contains(strings.Join(rows, "\n"), "(No output)") {
		t.Errorf("empty result: %q", rows)
	}
}
