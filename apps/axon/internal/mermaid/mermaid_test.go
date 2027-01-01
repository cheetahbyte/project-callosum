package mermaid

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/rivo/uniseg"
)

func TestMain(m *testing.M) {
	RunHelper()
	os.Exit(m.Run())
}

func TestRenderSupportedDiagrams(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		labels       []string
	}{
		{"flow", "graph TD\nA[Start] -->|go| B[Done]", []string{"Start", "Done", "go", "▼", "┌"}},
		{"sequence", "sequenceDiagram\nAlice->>Bob: Hello\nBob-->>Alice: Reply", []string{"Alice", "Bob", "Hello", "Reply", "►"}},
		{"er", "erDiagram\nCUSTOMER ||--o{ ORDER : places", []string{"CUSTOMER", "ORDER", "places", "||", "o{"}},
		{"subgraph", "graph TD\nsubgraph Group\nA --> B\nend", []string{"Group", "A", "B", "┌"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Render(tc.source, 100)
			if !ok {
				t.Fatal("not drawn")
			}
			text := strings.Join(got, "\n")
			for _, label := range tc.labels {
				if !strings.Contains(text, label) {
					t.Errorf("missing %q in:\n%s", label, text)
				}
			}
			for _, row := range got {
				if uniseg.StringWidth(row) > 100 {
					t.Errorf("row too wide: %q", row)
				}
			}
		})
	}
}

func TestRenderFallsBack(t *testing.T) {
	for _, src := range []string{
		"", "pie\n\"a\": 1", "stateDiagram-v2\n[*] --> Idle", "classDiagram\nA <|-- B",
		"sequenceDiagram\nend", "graph TD\nA-->B\n" + strings.Repeat("x", maxSource),
		"graph TD\nA-->B\n" + strings.Repeat("\n", maxLines), "graph TD\nA[\x1b[2J] --> B",
	} {
		if got, ok := Render(src, 80); ok || got != nil {
			t.Errorf("unexpected drawing for %q: %q", src, got)
		}
	}
	for _, w := range []int{-1, 0, 6, 9} {
		if got, ok := Render("graph LR\nA[Long label] --> B[Another long label]", w); ok || got != nil {
			t.Errorf("drawn at width %d: %q", w, got)
		}
	}
}

func TestRenderChecksEveryDiagramWidth(t *testing.T) {
	for _, src := range []string{
		"graph LR\nA[First step] --> B[Second step] --> C[Third step]",
		"sequenceDiagram\nAlice->>Bob: Long message that needs space",
		"erDiagram\nCUSTOMER ||--o{ ORDER : places",
	} {
		if _, ok := Render(src, 120); !ok {
			t.Fatalf("not drawn at full width: %s", src)
		}
		if got, ok := Render(src, 8); ok {
			t.Errorf("oversized drawing accepted: %q", got)
		}
	}
}

func TestHelperUsesPlainBoundedOutput(t *testing.T) {
	input, _ := json.Marshal(request{Source: "graph LR\nclassDef red color:#ff0000\nA:::red --> B", Width: 80})
	var out bytes.Buffer
	if err := helper(bytes.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	var text string
	if err := json.Unmarshal(out.Bytes(), &text); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "\x1b") || !strings.Contains(text, "A") || !strings.Contains(text, "B") {
		t.Fatalf("output = %q", text)
	}
}

func TestRowsRejectUnsafeOrOversizedOutput(t *testing.T) {
	for _, text := range []string{
		"", "   \n", "\x1b[2J", "a\tb", "a\x00b", "a\u2028b", strings.Repeat("世", 5),
		strings.Repeat("x\n", maxLines+1), strings.Repeat("x", maxOutput+1),
	} {
		if got, ok := rows(text, 8); ok || got != nil {
			t.Errorf("accepted %q", text)
		}
	}
	if _, ok := rows(strings.Repeat(strings.Repeat("x", 101)+"\n", maxLines), 101); ok {
		t.Error("accepted output over cell budget")
	}
	got, ok := rows("世  \n", 2)
	if !ok || len(got) != 1 || got[0] != "世" {
		t.Fatalf("rows = %q, %v", got, ok)
	}
}

func TestLimitedBuffer(t *testing.T) {
	var b limitedBuffer
	if n, err := b.Write([]byte("ok")); n != 2 || err != nil {
		t.Fatalf("write = %d, %v", n, err)
	}
	if _, err := b.Write(make([]byte, maxOutput)); err == nil {
		t.Fatal("oversized write accepted")
	}
	if b.buf.String() != "ok" {
		t.Fatal("oversized write changed buffer")
	}
}
