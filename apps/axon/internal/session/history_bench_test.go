package session

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

// BenchmarkOpenLongSession measures the existing synchronous Open(path): the
// whole replay of a persisted log into the model-context message list. It
// excludes the UI, transcript rendering, and process startup, so it is only
// the restore-cost baseline a lazy history pager would have to beat, not the
// time to a usable restored transcript.
//
// Fixtures are generated once per run in a temporary AXON_HOME, outside the
// timed portion, as valid JSONL (header line plus Entry lines) through the
// package's own header and encodeEntry. Nothing outside the temp directory
// is touched, and there is no network or provider.
func BenchmarkOpenLongSession(b *testing.B) {
	root := b.TempDir()
	b.Setenv("AXON_HOME", root)

	cases := []struct {
		name      string
		entries   int
		compacted bool
	}{
		{"entries=2000", 2000, false},
		{"entries=20000", 20000, false},
		{"entries=20000/compacted", 20000, true},
	}
	for _, c := range cases {
		path, size, want := writeLongSession(b, root, c.name, c.entries, c.compacted)
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(size)
			b.ReportAllocs()
			var last *Log
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				l, err := Open(path)
				if err != nil {
					b.Fatal(err)
				}
				last = l
			}
			b.StopTimer()
			// Correctness, not latency: the replay kept what the fixture holds.
			if got := len(last.Messages()); got != want {
				b.Fatalf("restored %d messages, want %d", got, want)
			}
			b.ReportMetric(float64(size), "file-bytes")
			b.ReportMetric(float64(c.entries), "entries")
			b.ReportMetric(float64(want), "messages")
			// Open reads the file in chunks of replayChunk through one
			// io.ReadFull each (plus the 4 KiB header read); this is the
			// derived chunk count, not a measured syscall count.
			b.ReportMetric(float64((size+replayChunk-1)/replayChunk), "chunks")
			runtime.KeepAlive(last)
			b.Logf("fixture %s: %d entries, %d bytes (%.2f MiB), %d messages restored, session %s",
				c.name, c.entries, size, float64(size)/(1<<20), want, last.ID())
		})
	}
}

// writeLongSession writes a log of exactly entries lines after the header
// and returns its path, size, and the number of messages Open must restore.
// The mix repeats user, assistant with a tool call, the matching tool
// result, and a closing assistant answer. With compacted, a compaction
// entry replaces the first 90% of the messages in memory.
func writeLongSession(b *testing.B, root, _ string, entries int, compacted bool) (path string, size int64, restored int) {
	b.Helper()
	cwd := filepath.Join(root, "work")
	l := Create(root, cwd, "")
	path = l.path
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.Fatal(err)
	}

	var buf strings.Builder
	head, err := json.Marshal(l.head)
	if err != nil {
		b.Fatal(err)
	}
	buf.Write(head)
	buf.WriteByte('\n')

	usage := &core.Usage{Input: 1200, Output: 340, CacheRead: 9000, Cost: 0.0123}
	compactAt := entries * 9 / 10 // entry index of the compaction line
	firstKept := ""
	messages := 0
	for i := 0; i < entries; i++ {
		turn, step := i/4, i%4
		id := fmt.Sprintf("e%07d", i)
		call := fmt.Sprintf("call_%07d", turn)
		var m core.Message
		switch {
		case compacted && i == compactAt:
			e := Entry{Kind: KindCompaction, ID: id, Summary: sentence(i, 40), FirstKept: firstKept,
				ReadFiles: []string{"internal/session/log.go"}, ModifiedFiles: []string{"cmd/axon/main.go"}, TokensBefore: 180000}
			writeEntry(b, &buf, e)
			continue
		case step == 0:
			m = core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: userText(turn)}}}
		case step == 1:
			m = core.Message{Role: core.RoleAssistant, Provider: "bench", Model: "bench-1", Usage: usage, StopReason: core.StopToolCalls,
				Blocks: []core.Block{
					{Type: core.BlockText, Text: assistantText(turn, 1)},
					{Type: core.BlockToolCall, CallID: call, Name: "read",
						Args: json.RawMessage(fmt.Sprintf(`{"path":"internal/pkg%03d/файл_%d.go","offset":%d,"limit":400}`, turn%97, turn, turn%50))},
				}}
		case step == 2:
			m = core.Message{Role: core.RoleTool, CallID: call, ToolName: "read",
				Blocks: []core.Block{{Type: core.BlockText, Text: toolText(turn)}}}
		default:
			m = core.Message{Role: core.RoleAssistant, Provider: "bench", Model: "bench-1", Usage: usage, StopReason: core.StopEnd,
				Blocks: []core.Block{{Type: core.BlockText, Text: assistantText(turn, 3)}}}
		}
		if compacted && step == 0 && firstKept == "" && i >= compactAt-compactAt/9 && i < compactAt {
			firstKept = id // keep roughly the last tenth before the compaction
		}
		writeEntry(b, &buf, Entry{Kind: KindMessage, ID: id, Message: &m})
		messages++
	}
	if compacted {
		// Messages kept: from firstKept up to the compaction line, plus the summary.
		kept := 0
		for i := 0; i < compactAt; i++ {
			if fmt.Sprintf("e%07d", i) == firstKept {
				kept = compactAt - i
				break
			}
		}
		restored = 1 + kept
		// Entries after the compaction line are all messages too.
		restored += entries - compactAt - 1
	} else {
		restored = messages
	}
	if err := os.WriteFile(path, []byte(buf.String()), 0o600); err != nil {
		b.Fatal(err)
	}
	return path, int64(buf.Len()), restored
}

func writeEntry(b *testing.B, w *strings.Builder, e Entry) {
	b.Helper()
	line, err := encodeEntry(&e)
	if err != nil {
		b.Fatal(err)
	}
	w.Write(line)
}

var words = strings.Fields("restore the session transcript lazily so older history streams in while the newest turns are usable " +
	"naïve café über 日本語のテキスト 🚀 résumé Ωmega прибор tool call result scroll buffer ring render")

func sentence(seed, n int) string {
	var s strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			s.WriteByte(' ')
		}
		s.WriteString(words[(seed*7+i*13)%len(words)])
	}
	return s.String()
}

func userText(turn int) string {
	return fmt.Sprintf("Turn %d: please look at the failing test and fix it. %s\n\n```go\nfunc TestCase%d(t *testing.T) {\n\tgot := \"héllo\\n\"\n\tif got != want { t.Fatal(\"日本語\") }\n}\n```\n",
		turn, sentence(turn, 60), turn)
}

func assistantText(turn, part int) string {
	return fmt.Sprintf("%s\n\n```go\nfunc fix%d() error {\n\tif err := run(\"arg\\t\"); err != nil {\n\t\treturn fmt.Errorf(\"wrap: %%w\", err)\n\t}\n\treturn nil\n}\n```\n\n%s 🙂\n",
		sentence(turn+part, 90), turn, sentence(turn+part*3, 120))
}

func toolText(turn int) string {
	var s strings.Builder
	for i := 0; i < 90; i++ {
		fmt.Fprintf(&s, "%4d\t// %s\n\tfunc handler%d_%d(ctx context.Context) { log.Printf(\"%%q\", \"ü\\\\n\") }\n", i+1, sentence(turn+i, 6), turn, i)
	}
	return s.String()
}
