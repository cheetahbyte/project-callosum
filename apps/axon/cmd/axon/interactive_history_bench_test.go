package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tui"
)

// benchLog writes a log of entries entries of about 4 KiB each, 8 MiB per 2000: a user
// message, a reply with Markdown and a code fence and a tool call, its
// result, and a closing reply.
func benchLog(b *testing.B, entries int) string {
	b.Helper()
	root := b.TempDir()
	b.Setenv("AXON_HOME", root)
	l := session.Create(root, "/work", "")
	para := strings.Repeat("Some **bold** text, `code`, and a [link](https://example.com). ", 40)
	fence := "```go\nfunc main() {\n\tfmt.Println(\"hello\")\n}\n```\n"
	result := strings.Repeat("line of tool output that goes on for a while\n", 120)
	for i := 0; i < entries; i++ {
		turn := i / 4
		call := fmt.Sprint("call", turn)
		var m core.Message
		switch i % 4 {
		case 0:
			m = core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: fmt.Sprintf("Turn %d. %s", turn, para)}}}
		case 1:
			args, _ := json.Marshal(map[string]any{"path": fmt.Sprintf("pkg/file%d.go", turn)})
			m = core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
				{Type: core.BlockText, Text: para + "\n\n" + fence + "\n" + para},
				{Type: core.BlockToolCall, CallID: call, Name: "read", Args: args},
			}}
		case 2:
			m = core.Message{Role: core.RoleTool, CallID: call, ToolName: "read", Blocks: []core.Block{{Type: core.BlockText, Text: result}}}
		default:
			m = core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "## Done\n\n- one\n- two\n\n" + para + "\n\n" + fence}}}
		}
		if err := l.Append(session.Entry{Kind: session.KindMessage, Message: &m}); err != nil {
			b.Fatal(err)
		}
	}
	return l.Path()
}

// BenchmarkHistoryTailPage measures the first view of a resumed log: opening
// it for History, reading its tail, and rendering 100 rows with Markdown
// and syntax highlighting, as showTail does for a window 50 rows high. It
// excludes the terminal, the frame, process startup, and app.Open; the
// startup as a whole is measured by scripts/resume-budget.sh.
func BenchmarkHistoryTailPage(b *testing.B) {
	for _, entries := range []int{2000, 20000} {
		path := benchLog(b, entries)
		fi, err := os.Stat(path)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprint("entries=", entries), func(b *testing.B) {
			b.ReportMetric(float64(fi.Size()), "file-bytes")
			hv := historyView{inner: 116, highlight: true, mermaid: true, links: true, thinking: true}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				h, err := session.OpenHistory(path)
				if err != nil {
					b.Fatal(err)
				}
				p, err := hv.tailPage(logHistory{h}, 100)
				if err != nil || len(p.Lines) < 100 {
					b.Fatalf("%d rows, %v", len(p.Lines), err)
				}
				_ = h.Close()
			}
		})
	}
}

// BenchmarkHistoryOlderPage measures one page of older history: reading
// before a place in the middle of the log and rendering MaxPageLines rows.
func BenchmarkHistoryOlderPage(b *testing.B) {
	path := benchLog(b, 20000)
	h, err := session.OpenHistory(path)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	_, mid, _ := h.Before(h.Start()+(h.End()-h.Start())/2, 1)
	hv := historyView{inner: 116, highlight: true, mermaid: true, links: true, thinking: true, maxRows: 400, readBytes: historyPageBytes}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := hv.olderPage(logHistory{h}, tuiPos(mid)); err != nil {
			b.Fatal(err)
		}
	}
}

func tuiPos(off int64) tui.HistPos { return tui.HistPos{Off: off} }
