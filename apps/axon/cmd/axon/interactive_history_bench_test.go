package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
	"github.com/cheetahbyte/project-callosum/client"
)

func benchTurns(turns int) []client.DetailedTurn {
	para := strings.Repeat("Some **bold** text, `code`, and a [link](https://example.com). ", 40)
	fence := "```go\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n```\n"
	content, _ := json.Marshal(map[string]string{"content": strings.Repeat("line of tool output that goes on for a while\n", 120)})
	first, last := para+"\n\n"+fence+"\n"+para, "## Done\n\n- one\n- two\n\n"+para+"\n\n"+fence
	out := make([]client.DetailedTurn, turns)
	for i := range out {
		out[i] = client.DetailedTurn{
			RunID: fmt.Sprint("run", i), Prompt: fmt.Sprintf("Turn %d. %s", i, para), Outcome: "completed", Retained: true, Answer: first + last,
			Replies: []client.SavedReply{
				{RequestID: "q1", Text: first, Calls: []client.SavedCall{{
					OperationID: "o1", Tool: "read", State: "confirmed", Outcome: "ok",
					Arguments: fmt.Sprintf(`{"path":"pkg/file%d.go"}`, i), Result: &client.SavedResult{Content: string(content)},
				}}},
				{RequestID: "q2", Text: last},
			},
		}
	}
	return out
}

func benchSource(turns []client.DetailedTurn) *callosumSource {
	return &callosumSource{load: callosumPages(turns, callosumTurnPage)}
}

func BenchmarkHistoryTailPage(b *testing.B) {
	for _, n := range []int{500, 5000} {
		turns := benchTurns(n)
		b.Run(fmt.Sprint("turns=", n), func(b *testing.B) {
			hv := historyView{inner: 116, highlight: true, mermaid: true, links: true, thinking: true, maxBytes: tui.MaxPageBytes}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				p, err := hv.tailPage(benchSource(turns), 100)
				if err != nil || len(p.Lines) < 100 {
					b.Fatalf("%d rows, %v", len(p.Lines), err)
				}
			}
		})
	}
}

func BenchmarkHistoryOlderPage(b *testing.B) {
	const turns = 5000
	h := benchSource(benchTurns(turns))
	if err := h.ensure(); err != nil {
		b.Fatal(err)
	}
	hv := historyView{inner: 116, highlight: true, mermaid: true, links: true, thinking: true, maxRows: 400, readBytes: historyPageBytes, maxBytes: tui.MaxPageBytes}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := hv.olderPage(h, tui.HistPos{Off: turns / 2 * callosumTurnSpan}); err != nil {
			b.Fatal(err)
		}
	}
}
