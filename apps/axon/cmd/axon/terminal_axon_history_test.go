package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// logHistory reads a log file as the terminal sees it, without the RPC
// connection in between.
type logHistory struct{ *session.History }

func (h logHistory) Before(end int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error) {
	es, start, err := h.History.Before(end, maxBytes)
	return historyRecords(es), start, err
}

func (h logHistory) From(start, limit int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error) {
	es, end, err := h.History.From(start, limit, maxBytes)
	return historyRecords(es), end, err
}

// historyLog writes a log with tool calls, a compaction that drops the
// first messages from the model's context, and one reply much longer than
// a page.
func historyLog(t *testing.T) logHistory {
	t.Helper()
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	l := session.Create(root, "/work", "")
	add := func(e session.Entry) {
		t.Helper()
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	add(session.Entry{Kind: session.KindModelChange, Provider: "p", Model: "m"})
	for i := 0; i < 12; i++ {
		add(session.Entry{Kind: session.KindMessage, Message: textMsg(core.RoleUser, fmt.Sprintf("question %d", i))})
		args, _ := json.Marshal(map[string]string{"command": fmt.Sprintf("echo %d", i)})
		add(session.Entry{Kind: session.KindMessage, Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
			{Type: core.BlockThinking, Text: "pondering"},
			{Type: core.BlockText, Text: fmt.Sprintf("Running **%d**.", i)},
			{Type: core.BlockToolCall, CallID: fmt.Sprint("c", i), Name: "bash", Args: args},
		}}})
		res := textMsg(core.RoleTool, fmt.Sprintf("out %d", i))
		res.CallID, res.ToolName, res.IsError = fmt.Sprint("c", i), "bash", i%3 == 0
		add(session.Entry{Kind: session.KindMessage, Message: res})
		if i == 4 {
			failed, code := false, 2
			add(session.Entry{Kind: session.KindCheck, Text: "make check", Path: "AGENTS.md", Passed: &failed, ExitCode: &code, ElapsedMS: 1500})
			add(session.Entry{Kind: session.KindCheck, Paths: []string{"step one"}, Passed: &failed})
		}
		if i == 6 {
			var long []string
			for j := 0; j < 40; j++ {
				long = append(long, fmt.Sprintf("paragraph %d", j))
			}
			add(session.Entry{Kind: session.KindMessage, Message: textMsg(core.RoleAssistant, strings.Join(long, "\n\n"))})
			add(session.Entry{Kind: session.KindCompaction, Summary: "summary", FirstKept: "x"})
		}
	}
	h, err := session.OpenHistoryAt(l.Path(), l.End())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return logHistory{h}
}

func TestAxonHistoryRendersTheLogNotTheModelContext(t *testing.T) {
	all := tui.PlainText(fullRender(t, historyLog(t), testView()))
	for _, want := range []string{"question 0", "out 0", "paragraph 39", "Context compacted.", "make check", "step one", "question 11"} {
		if !strings.Contains(all, want) {
			t.Errorf("history lacks %q", want)
		}
	}
}

func TestAxonHistoryPagesMatchTheWholeRendering(t *testing.T) {
	h := historyLog(t)
	expectPagesBackward(t, h, testView())
	expectPagesForward(t, h, testView())
}

func TestHistoryQuietActivitySpansAssistantTurns(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	l := session.Create(root, "/work", "")
	add := func(m *core.Message) {
		t.Helper()
		if err := l.Append(session.Entry{Kind: session.KindMessage, Message: m}); err != nil {
			t.Fatal(err)
		}
	}
	add(textMsg(core.RoleUser, "Check the directory"))
	for i, command := range []string{"ls", "pwd"} {
		b := core.Block{Type: core.BlockText, Text: "Looking now."}
		if i != 0 {
			b = core.Block{Type: core.BlockThinking, Text: "Reviewing output"}
		}
		add(&core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
			b, {Type: core.BlockToolCall, CallID: command, Name: "bash", Args: json.RawMessage(fmt.Sprintf(`{"command":%q}`, command))},
		}})
		add(&core.Message{Role: core.RoleTool, CallID: command, ToolName: "bash"})
	}
	add(textMsg(core.RoleAssistant, "Done."))
	h, err := session.OpenHistoryAt(l.Path(), l.End())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	hv := testView()
	hv.maxRows, hv.readBytes = 50, 1 // read each history unit on its own
	page, err := hv.olderPage(logHistory{h}, tui.HistPos{Off: h.End()})
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, row := range page.Lines {
		rows = append(rows, row.Text)
	}
	q, d := views(rows)
	if got := strings.Join(q, "\n"); !strings.Contains(got, "· Looking now.\n\n▸ 2 commands\n\nDone.") {
		t.Errorf("quiet history %q", q)
	}
	if got := strings.Join(d, "\n"); !strings.Contains(got, "▸ Bash(ls) · no output\n\n✻ Reviewing output\n\n▸ Bash(pwd)") {
		t.Errorf("detailed history %q", d)
	}
}

// An entry the transcript does not show, such as the mode message of /ro
// during a run, between a call and its result leaves them one tool.
func TestHistoryHiddenEntryKeepsACallWithItsResult(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	l := session.Create(root, "/work", "")
	args, _ := json.Marshal(map[string]string{"command": "echo hi"})
	res := textMsg(core.RoleTool, "hi")
	res.CallID, res.ToolName = "c1", "bash"
	for _, e := range []session.Entry{
		{Kind: session.KindMessage, Message: textMsg(core.RoleUser, "run it")},
		{Kind: session.KindMessage, Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "c1", Name: "bash", Args: args}}}},
		{Kind: session.KindInjected, Source: "mode", Mode: session.ModeReadOnly, Message: textMsg(core.RoleUser, "read-only now")},
		{Kind: session.KindMessage, Message: res},
	} {
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	h, err := session.OpenHistoryAt(l.Path(), l.End())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	hv := testView()
	all := tui.PlainText(fullRender(t, logHistory{h}, hv))
	if strings.Contains(all, unansweredCallText) || strings.Count(all, "echo hi") != 1 {
		t.Fatalf("rendered:\n%s", all)
	}
	hv.maxRows, hv.readBytes = 1, 1
	p, err := hv.olderPage(logHistory{h}, tui.HistPos{Off: h.End()})
	if err != nil {
		t.Fatal(err)
	}
	if got := tui.PlainText(joined(p.Lines)); strings.Contains(got, unansweredCallText) {
		t.Fatalf("last page:\n%s", got)
	}
}
