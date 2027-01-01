package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func textMsg(role core.Role, text string) *core.Message {
	return &core.Message{Role: role, Blocks: []core.Block{{Type: core.BlockText, Text: text}}}
}

// sampleHistory is a conversation with tool calls, a compaction, a check, and
// one reply much longer than a page. Its positions are in order and nothing
// more: neighbors are one apart or far apart, whatever their records hold.
func sampleHistory() memoryHistory {
	var h memoryHistory
	pos := int64(3)
	add := func(r terminalapi.HistoryRecord) {
		r.Pos = pos
		h.records = append(h.records, r)
		if len(h.records)%3 == 0 {
			pos += 1 << 40
		} else {
			pos++
		}
		h.end = pos
	}
	for i := range 12 {
		add(terminalapi.HistoryRecord{Boundary: true, Message: textMsg(core.RoleUser, fmt.Sprintf("question %d", i))})
		args, _ := json.Marshal(map[string]string{"command": fmt.Sprintf("echo %d", i)})
		add(terminalapi.HistoryRecord{Boundary: true, Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
			{Type: core.BlockThinking, Text: "pondering"},
			{Type: core.BlockText, Text: fmt.Sprintf("Running **%d**.", i)},
			{Type: core.BlockToolCall, CallID: fmt.Sprint("c", i), Name: "bash", Args: args},
		}}})
		if i == 9 {
			continue // the run was aborted before the result
		}
		res := textMsg(core.RoleTool, fmt.Sprintf("out %d", i))
		res.CallID, res.ToolName, res.IsError = fmt.Sprint("c", i), "bash", i%3 == 0
		add(terminalapi.HistoryRecord{Message: res})
		if i == 6 {
			var long []string
			for j := range 40 {
				long = append(long, fmt.Sprintf("paragraph %d", j))
			}
			add(terminalapi.HistoryRecord{Boundary: true, Message: textMsg(core.RoleAssistant, strings.Join(long, "\n\n"))})
			add(terminalapi.HistoryRecord{Boundary: true, Compacted: true})
			add(terminalapi.HistoryRecord{Boundary: true, Check: &core.CheckResult{Command: "make check", ExitCode: 2}})
			add(terminalapi.HistoryRecord{Boundary: true, Check: &core.CheckResult{OpenSteps: []string{"step one"}}})
		}
	}
	return h
}

func testView() historyView {
	return historyView{inner: 60, thinking: true, maxRows: 7, readBytes: 300, maxBytes: 1 << 20}
}

func joined(lines []tui.PageLine) string {
	var b strings.Builder
	for _, l := range lines {
		if l.User {
			b.WriteString("U|")
		}
		b.WriteString(l.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

func fullRender(t *testing.T, h historySource, hv historyView) string {
	t.Helper()
	r, end, err := hv.rowsFrom(h, h.Start(), h.End(), 1<<30)
	if err != nil || end != h.End() {
		t.Fatalf("read up to %d of %d: %v", end, h.End(), err)
	}
	return joined(r.lines)
}

func TestHistoryKeepsInlineImageMarkers(t *testing.T) {
	for _, text := range []string{"before [Image #1] after", "legacy"} {
		m := textMsg(core.RoleUser, text)
		m.Blocks = append(m.Blocks, core.Block{Type: core.BlockImage, MIME: "image/png", Blob: "image.png"})
		page := testView().render([]terminalapi.HistoryRecord{{Boundary: true, Message: m}}, 0)
		var rows []string
		for _, line := range page.lines {
			if line.User {
				rows = append(rows, tui.PlainText(line.Text))
			}
		}
		want := text
		if text == "legacy" {
			want += " [Image #1]"
		}
		if len(rows) != 1 || !strings.Contains(rows[0], want) || strings.Count(rows[0], "[Image #1]") != 1 {
			t.Errorf("history for %q = %q, want one row containing %q", text, rows, want)
		}
	}
}

func TestHistoryRendersEveryKindOfRecord(t *testing.T) {
	h := sampleHistory()
	all := fullRender(t, h, testView())
	for _, want := range []string{"question 0", "Running", "echo 0", "out 0", "paragraph 39", "Context compacted.", "make check", "step one", unansweredCallText, "question 11", "pondering"} {
		if !strings.Contains(tui.PlainText(all), want) && !strings.Contains(all, want) {
			t.Errorf("history lacks %q", want)
		}
	}
	if !strings.Contains(all, "U|") {
		t.Error("user rows are not marked for shading")
	}
}

func TestHistoryPagesBackwardMatchTheWholeRendering(t *testing.T) {
	expectPagesBackward(t, sampleHistory(), testView())
}

// expectPagesBackward pages from the end to the start, and checks that the
// pages keep to the bounds of hv and cover every row once.
func expectPagesBackward(t *testing.T, h historySource, hv historyView) {
	t.Helper()
	want := fullRender(t, h, hv)
	var pages []string
	at := tui.HistPos{Off: h.End()}
	for i := 0; ; i++ {
		if i > 1000 {
			t.Fatal("paging never reaches the start")
		}
		p, err := hv.olderPage(h, at)
		if err != nil {
			t.Fatal(err)
		}
		if p.End != at || len(p.Lines) == 0 || len(p.Lines) > hv.maxRows || pageBytes(p.Lines) > hv.maxBytes {
			t.Fatalf("page %+v..%+v of %d lines for %+v", p.Start, p.End, len(p.Lines), at)
		}
		pages = append([]string{joined(p.Lines)}, pages...)
		if p.Start.Off == 0 && p.Start.Row == 0 {
			break
		}
		at = p.Start
	}
	if got := strings.Join(pages, ""); got != want {
		t.Fatalf("paged backward:\n%s\nwhole:\n%s", got, want)
	}
}

func TestHistoryPagesForwardMatchTheWholeRendering(t *testing.T) {
	expectPagesForward(t, sampleHistory(), testView())
}

// expectPagesForward is expectPagesBackward from the start to the end.
func expectPagesForward(t *testing.T, h historySource, hv historyView) {
	t.Helper()
	want := fullRender(t, h, hv)
	limit := tui.HistPos{Off: h.End()}
	var got strings.Builder
	at := tui.HistPos{}
	for i := 0; ; i++ {
		if i > 1000 {
			t.Fatal("paging never reaches the end")
		}
		p, err := hv.newerPage(h, at, limit)
		if err != nil {
			t.Fatal(err)
		}
		if p.Start != at || len(p.Lines) == 0 || len(p.Lines) > hv.maxRows || pageBytes(p.Lines) > hv.maxBytes {
			t.Fatalf("page %+v of %d lines for %+v", p.Start, len(p.Lines), at)
		}
		got.WriteString(joined(p.Lines))
		if p.End == limit {
			break
		}
		at = p.End
	}
	if got.String() != want {
		t.Fatalf("paged forward:\n%s\nwhole:\n%s", got.String(), want)
	}
}

func TestHistoryTailShowsTheLastMessage(t *testing.T) {
	h := sampleHistory()
	p, err := testView().tailPage(h, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Lines) < 10 || !strings.Contains(joined(p.Lines), "question 11") {
		t.Fatalf("tail %q", joined(p.Lines))
	}
	if p.End != (tui.HistPos{Off: h.End()}) {
		t.Fatalf("tail ends at %+v", p.End)
	}
}

func TestBootTypingEditsOnlyText(t *testing.T) {
	cases := []struct {
		k     tui.Key
		empty bool
		want  bool
	}{
		{tui.Key{Rune: 'a'}, true, true},
		{tui.Key{Rune: '?'}, true, false},
		{tui.Key{Rune: '?'}, false, true},
		{tui.Key{Name: "backspace"}, false, true},
		{tui.Key{Name: "enter"}, false, false},
		{tui.Key{Name: "ctrl+c"}, false, false},
		{tui.Key{Name: "wheelup"}, false, false},
		{tui.Key{Paste: "x"}, false, false},
		{tui.Key{Rune: 'x', Alt: true}, false, false},
	}
	for _, c := range cases {
		if got := bootTyping(c.k, c.empty); got != c.want {
			t.Errorf("%+v at an empty prompt %v: %v", c.k, c.empty, got)
		}
	}
}

func TestBootKeysHoldEverythingAfterTheFirstHeldKey(t *testing.T) {
	a := &attachUI{editor: tui.NewEditor(nil)}
	for _, k := range []tui.Key{{Rune: 'h'}, {Rune: 'i'}, {Name: "enter"}, {Rune: 'x'}} {
		a.bootKey(k)
	}
	if a.editor.Text() != "hi" {
		t.Fatalf("prompt %q, want the text typed before Enter", a.editor.Text())
	}
	if len(a.bootKeys) != 2 || a.bootKeys[0].Name != "enter" || a.bootKeys[1].Rune != 'x' {
		t.Fatalf("held %+v", a.bootKeys)
	}
}

func pageBytes(lines []tui.PageLine) int {
	n := 0
	for _, l := range lines {
		n += tui.PageLineBytes(l)
	}
	return n
}

// A page of many wide, styled rows stays within the byte budget, and the
// pages still cover every row once.
func TestHistoryPagesKeepToTheByteBudget(t *testing.T) {
	hv := historyView{inner: 60, thinking: true, maxRows: 400, readBytes: 300, maxBytes: 500}
	expectPagesBackward(t, sampleHistory(), hv)
	expectPagesForward(t, sampleHistory(), hv)
}

// Scrolling back and then down again reaches the same rows, also when a page
// starts in the middle of a record.
func TestHistoryNewerPageReturnsFromAnOlderOne(t *testing.T) {
	h, hv := sampleHistory(), testView()
	limit := tui.HistPos{Off: h.End()}
	split := false
	for at := limit; ; {
		older, err := hv.page(h, tui.HistoryNeed{Dir: tui.HistoryOlder, At: at})
		if err != nil {
			t.Fatal(err)
		}
		split = split || older.Start.Row > 0
		newer, err := hv.page(h, tui.HistoryNeed{Dir: tui.HistoryNewer, At: older.Start, Limit: at})
		if err != nil {
			t.Fatal(err)
		}
		if newer.Start != older.Start || newer.End != older.End || joined(newer.Lines) != joined(older.Lines) {
			t.Fatalf("down from %+v: %+v..%+v\n%s\nwant up to %+v\n%s", older.Start, newer.Start, newer.End, joined(newer.Lines), at, joined(older.Lines))
		}
		if older.Start == (tui.HistPos{}) {
			break
		}
		at = older.Start
	}
	if !split {
		t.Fatal("no page started within a record")
	}
	first, err := hv.page(h, tui.HistoryNeed{Dir: tui.HistoryFirst, Limit: limit})
	if err != nil || first.Start != (tui.HistPos{}) || !strings.Contains(joined(first.Lines), "question 0") {
		t.Fatalf("first page from %+v (%v):\n%s", first.Start, err, joined(first.Lines))
	}
}

// One row longer than the budget is a page of its own, not skipped.
func TestHistoryPageHoldsARowOverTheBudget(t *testing.T) {
	h := sampleHistory()
	hv := historyView{inner: 60, thinking: true, maxRows: 400, readBytes: 300, maxBytes: 5}
	p, err := hv.olderPage(h, tui.HistPos{Off: h.End()})
	if err != nil || len(p.Lines) != 1 {
		t.Fatalf("page of %d lines (%v)", len(p.Lines), err)
	}
}

// The production budget fits the transcript's cap for the refusal there.
func TestHistoryPageBudgetFitsTheTranscript(t *testing.T) {
	hv := (&attachUI{}).historyView()
	if 2*hv.maxBytes > tui.MaxTranscriptBytes || 2*hv.maxRows > tui.MaxTranscriptLines {
		t.Fatalf("budget %d bytes, %d rows", hv.maxBytes, hv.maxRows)
	}
}

func TestHistoryReplaysCallsInBothViews(t *testing.T) {
	read := func(id, path string) core.Block {
		args, _ := json.Marshal(map[string]string{"path": path})
		return core.Block{Type: core.BlockToolCall, CallID: id, Name: "read", Args: args}
	}
	result := func(id string, failed bool) terminalapi.HistoryRecord {
		m := textMsg(core.RoleTool, "x")
		m.CallID, m.ToolName, m.IsError = id, "read", failed
		return terminalapi.HistoryRecord{Message: m}
	}
	records := []terminalapi.HistoryRecord{
		{Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
			read("a", "a.go"), read("b", "b.go"), read("c", "a.go"),
		}}},
		result("a", true), result("b", false), result("c", false),
	}
	var lines []string
	for _, l := range testView().render(records, 0).lines {
		lines = append(lines, l.Text)
	}
	quiet, detail := views(lines)
	if want := []string{"", "▸ 3 reads"}; strings.Join(quiet, "|") != strings.Join(want, "|") {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
	if len(detail) != 7 || detail[2] != "  └  x" {
		t.Errorf("detailed view %q, want three calls and the error row", detail)
	}
}

func recordsOf(records ...terminalapi.HistoryRecord) memoryHistory {
	for i := range records {
		records[i].Pos = int64(i + 1)
	}
	return memoryHistory{records: records, end: int64(len(records) + 1)}
}

func TestHistoryQuietActivitySpansAssistantTurns(t *testing.T) {
	records := []terminalapi.HistoryRecord{{Boundary: true, Message: textMsg(core.RoleUser, "Check the directory")}}
	for i, command := range []string{"ls", "pwd"} {
		b := core.Block{Type: core.BlockText, Text: "Looking now."}
		if i != 0 {
			b = core.Block{Type: core.BlockThinking, Text: "Reviewing output"}
		}
		records = append(records,
			terminalapi.HistoryRecord{Boundary: i == 0, Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
				b, {Type: core.BlockToolCall, CallID: command, Name: "bash", Args: json.RawMessage(fmt.Sprintf(`{"command":%q}`, command))},
			}}},
			terminalapi.HistoryRecord{Message: &core.Message{Role: core.RoleTool, CallID: command, ToolName: "bash"}})
	}
	h := recordsOf(append(records, terminalapi.HistoryRecord{Boundary: true, Message: textMsg(core.RoleAssistant, "Done.")})...)
	hv := testView()
	hv.maxRows = 50
	page, err := hv.olderPage(h, tui.HistPos{Off: h.End()})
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

func TestHistoryHiddenEntryKeepsACallWithItsResult(t *testing.T) {
	res := textMsg(core.RoleTool, "hi")
	res.CallID, res.ToolName = "c1", "bash"
	h := recordsOf(
		terminalapi.HistoryRecord{Boundary: true, Message: textMsg(core.RoleUser, "run it")},
		terminalapi.HistoryRecord{Boundary: true, Message: &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{
			{Type: core.BlockToolCall, CallID: "c1", Name: "bash", Args: json.RawMessage(`{"command":"echo hi"}`)},
		}}},
		terminalapi.HistoryRecord{},
		terminalapi.HistoryRecord{Message: res},
	)
	hv := testView()
	all := tui.PlainText(fullRender(t, h, hv))
	if strings.Contains(all, unansweredCallText) || strings.Count(all, "echo hi") != 1 {
		t.Fatalf("rendered:\n%s", all)
	}
	hv.maxRows, hv.readBytes = 1, 1
	p, err := hv.olderPage(h, tui.HistPos{Off: h.End()})
	if err != nil {
		t.Fatal(err)
	}
	if got := tui.PlainText(joined(p.Lines)); strings.Contains(got, unansweredCallText) {
		t.Fatalf("last page:\n%s", got)
	}
}
