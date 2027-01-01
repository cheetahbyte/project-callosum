package tui

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/mermaid"
)

func TestMain(m *testing.M) {
	mermaid.RunHelper()
	os.Exit(m.Run())
}

const flowFence = "```mermaid\ngraph TD\n    A[Start] --> B{Ok?}\n    B -->|yes| C[Done]\n```\nafter\n"

func TestMermaidFenceIsDrawn(t *testing.T) {
	got := all(t, 80, flowFence)
	p := plainAll(got)
	want := []string{"mermaid", "  ┌───────┐", "  │       │", "  │ Start │", "  │       │", "  └───┬───┘"}
	if len(p) < len(want) || !slices.Equal(p[:len(want)], want) {
		t.Fatalf("drawing = %q", p)
	}
	if p[len(p)-1] != "after" {
		t.Fatalf("last line = %q", p[len(p)-1])
	}
	text := strings.Join(p, "\n")
	for _, s := range []string{"Done", "yes", "Ok?"} {
		if !strings.Contains(text, s) {
			t.Errorf("%q missing from %q", s, p)
		}
	}
	if strings.Contains(text, "-->") || strings.Contains(text, "graph TD") {
		t.Errorf("source still shown: %q", p)
	}
	if !strings.HasPrefix(got[0], styleDim) {
		t.Errorf("label not dim: %q", got[0])
	}
	for _, row := range got[1:] {
		if strings.Contains(row, "\x1b") {
			t.Errorf("drawing contains terminal styling: %q", row)
		}
	}
}

func TestMermaidInfoStringIsCaseInsensitive(t *testing.T) {
	got := plainAll(all(t, 80, "```Mermaid\ngraph TD\nA-->B\n```\n"))
	if strings.Contains(strings.Join(got, "\n"), "-->") {
		t.Fatalf("not drawn: %q", got)
	}
}

func TestBrokenMermaidFallsBackToSource(t *testing.T) {
	for _, src := range []string{"sequenceDiagram\nend", "pie\n    \"a\": 1", "classDiagram\n    A <|-- B", "stateDiagram-v2\n    [*] --> Idle"} {
		doc := "```mermaid\n" + src + "\n```\n"
		got := plainAll(all(t, 80, doc))
		want := []string{"mermaid"}
		for _, l := range strings.Split(src, "\n") {
			want = append(want, "  "+l)
		}
		if !slices.Equal(got, want) {
			t.Errorf("fallback = %q, want %q", got, want)
		}
	}
}

func TestMermaidTooWideFallsBackToSource(t *testing.T) {
	doc := "```mermaid\ngraph LR\n    A[a long label here] --> B[another long label] --> C[third long label]\n```\n"
	got := plainAll(all(t, 9, doc))
	if got[1] != "  graph LR" {
		t.Fatalf("got %q", got)
	}
}

func TestMermaidSettingOffShowsSource(t *testing.T) {
	m := NewMarkdown(80)
	m.SetMermaid(false)
	out := plainAll(append(m.Write(flowFence), m.Flush()...))
	want := []string{"mermaid", "  graph TD", "      A[Start] --> B{Ok?}", "      B -->|yes| C[Done]", "after"}
	if !slices.Equal(out, want) {
		t.Fatalf("got %q want %q", out, want)
	}
}

func TestMermaidPendingShowsSourceWhileOpen(t *testing.T) {
	m := NewMarkdown(80)
	var committed []string
	for _, chunk := range []string{"```mermaid\n", "graph TD\n", "A --> B\n", "B --> C"} {
		committed = append(committed, m.Write(chunk)...)
	}
	if p := plainAll(committed); !slices.Equal(p, []string{"mermaid"}) {
		t.Fatalf("committed while open = %q", p)
	}
	want := []string{"  graph TD", "  A --> B", "  B --> C"}
	if p := plainAll(m.Pending()); !slices.Equal(p, want) {
		t.Fatalf("pending = %q, want %q", p, want)
	}
	if p := plainAll(m.Pending()); !slices.Equal(p, want) {
		t.Fatalf("pending changed state: %q", p)
	}
	out := plainAll(m.Write("\n```\n"))
	if len(out) < 8 || strings.Contains(strings.Join(out, "\n"), "-->") {
		t.Fatalf("closing did not commit the drawing: %q", out)
	}
	if p := m.Pending(); len(p) != 0 {
		t.Fatalf("pending after close = %q", p)
	}
}

func TestMermaidUnclosedFenceIsDrawnAtFlush(t *testing.T) {
	m := NewMarkdown(80)
	m.Write("```mermaid\ngraph TD\nA --> B\n")
	out := plainAll(m.Flush())
	if len(out) < 5 || strings.Contains(strings.Join(out, "\n"), "-->") {
		t.Fatalf("flush = %q", out)
	}
	if got := m.Pending(); len(got) != 0 {
		t.Fatalf("pending after flush = %q", got)
	}
}

func TestMermaidInQuoteAndListFitsWidth(t *testing.T) {
	docs := []string{
		"> ```mermaid\n> graph TD\n> A --> B\n> ```\n> after\n",
		"- item\n\n  ```mermaid\n  sequenceDiagram\n  A->>B: hi\n  ```\n",
		"> ```mermaid\n> graph TD\n> A --> B\nplain again\n",
	}
	for _, d := range docs {
		for _, width := range []int{16, 24, 40, 80} {
			got := all(t, width, d)
			if drawn(got) {
				assertFits(t, width, got)
			}
		}
	}
	got := plainAll(all(t, 40, docs[0]))
	if got[1] != "│ ┌───┐" && !strings.HasPrefix(got[1], "│   ┌───┐") {
		t.Errorf("quote bar missing: %q", got)
	}
}

func TestMermaidDrawingFitsAtEveryWidth(t *testing.T) {
	doc := "```mermaid\nflowchart LR\n    A[Start here] -->|go| B{Decide}\n    B -->|yes| C[Finish]\n    B -->|no| D[Retry later]\n    D --> A\n```\n"
	for width := 10; width <= 120; width += 7 {
		got := all(t, width, doc)
		if drawn(got) {
			assertFits(t, width, got)
		}
		if width >= 60 && !drawn(got) {
			t.Errorf("not drawn at width %d", width)
		}
	}
}

func drawn(rows []string) bool {
	text := plain(strings.Join(rows, "\n"))
	return !strings.Contains(text, "-->") && !strings.Contains(text, "->>") && !strings.Contains(text, "flowchart") && !strings.Contains(text, "graph TD") && !strings.Contains(text, "sequenceDiagram")
}

func TestMermaidHugeFenceSpillsAsSource(t *testing.T) {
	var b strings.Builder
	b.WriteString("```mermaid\ngraph TD\n")
	for b.Len() < 2*maxChunk {
		b.WriteString("A --> B\n")
	}
	b.WriteString("```\n")
	doc := b.String()
	got := feedChunks(80, []string{doc})
	if lines := feedChunks(80, byLines(doc)); !slices.Equal(got, lines) {
		t.Fatal("whole and line by line differ")
	}
	if len(got) < 1000 || !strings.HasPrefix(plain(got[1]), "  graph TD") {
		t.Fatalf("got %d rows, first %q", len(got), got[:2])
	}
}

func TestMermaidSequenceFenceIsDrawn(t *testing.T) {
	doc := "```mermaid\nsequenceDiagram\n    A->>B: hi\n    B-->>A: yo\n```\n"
	got := plainAll(all(t, 60, doc))
	text := strings.Join(got, "\n")
	for _, part := range []string{"mermaid", "│ A │", "│ B │", "hi", "yo", "►", "◄", "┈"} {
		if !strings.Contains(text, part) {
			t.Errorf("missing %q in %q", part, got)
		}
	}
	if !drawn(got) {
		t.Fatalf("source shown instead of sequence: %q", got)
	}
	assertFits(t, 60, got)
}
