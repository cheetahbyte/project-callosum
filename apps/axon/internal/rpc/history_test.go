package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

func historyMessage(role core.Role, blocks ...core.Block) session.Entry {
	return session.Entry{Kind: session.KindMessage, Message: &core.Message{Role: role, Blocks: blocks}}
}

func historyText(text string) core.Block { return core.Block{Type: core.BlockText, Text: text} }

// historyLog writes a session with a tool round trip, an entry from before
// stable IDs, and a compaction, and returns its path.
func historyLog(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("AXON_HOME", home)
	log := session.Create(home, t.TempDir(), "")
	call := core.Block{Type: core.BlockToolCall, CallID: "c1", Name: "read", Args: json.RawMessage(`{}`)}
	for _, e := range []session.Entry{
		historyMessage(core.RoleUser, historyText("u1")),
		historyMessage(core.RoleAssistant, historyText("a1"), call),
		{Kind: session.KindMessage, Message: &core.Message{Role: core.RoleTool, CallID: "c1", ToolName: "read", Blocks: []core.Block{historyText("r1")}}},
		historyMessage(core.RoleUser, historyText("u2")),
	} {
		if err := log.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.OpenFile(log.Path(), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"kind":"message","message":{"role":"user","blocks":[{"type":"text","text":"legacy"}]}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	reopened, err := session.Open(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []session.Entry{
		{Kind: session.KindCompaction, Summary: "earlier work"},
		historyMessage(core.RoleAssistant, historyText("a2")),
		historyMessage(core.RoleUser, historyText("u3")),
	} {
		if err := reopened.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	return log.Path()
}

func historyDriver(t *testing.T, path string) *driverTest {
	t.Helper()
	log, err := session.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s := newDriverRuntime(t)
	s.Log, s.Agent = log, agent.New(agent.Options{Log: log})
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return s, nil }, nil)
	p.hello()
	return p
}

type historyPageResult struct {
	ids, labels []string
	more        bool
}

func (p *driverTest) page(params string) historyPageResult {
	p.t.Helper()
	r := p.success(p.request("history_page", params))
	var out historyPageResult
	for _, e := range r["entries"].([]any) {
		e := e.(map[string]any)
		id, _ := e["id"].(string)
		if id == "" {
			p.t.Fatalf("entry without id: %v", e)
		}
		label := e["kind"].(string)
		if m, ok := e["message"].(map[string]any); ok {
			label = fmt.Sprint(m["role"], ":", m["blocks"].([]any)[0].(map[string]any)["text"])
		}
		out.ids, out.labels = append(out.ids, id), append(out.labels, label)
	}
	out.more = r["has_more"].(bool)
	return out
}

func TestHistoryPageEntryIDCursors(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	path := historyLog(t)
	p := historyDriver(t, path)
	all := p.page(`{"max_bytes":262144}`)
	want := []string{"user:u1", "assistant:a1", "tool:r1", "user:u2", "user:legacy", "compaction", "assistant:a2", "user:u3"}
	if !reflect.DeepEqual(all.labels, want) || all.more {
		t.Fatalf("whole history: %v more %v", all.labels, all.more)
	}
	if !strings.HasPrefix(all.ids[4], "legacy-") || strings.HasPrefix(all.ids[3], "legacy-") {
		t.Fatalf("ids: %v", all.ids)
	}

	// Backward from the newest, one smallest page at a time: every entry
	// once, and the tool result stays with its call.
	var back []string
	page := p.page(`{"max_bytes":1}`)
	for range len(all.ids) + 1 {
		back = append(append([]string{}, page.ids...), back...)
		if !page.more {
			break
		}
		page = p.page(fmt.Sprintf(`{"before_id":%q,"max_bytes":1}`, page.ids[0]))
	}
	if !reflect.DeepEqual(back, all.ids) {
		t.Fatalf("backward pages %v, want %v", back, all.ids)
	}

	// Forward after the first entry, excluding it.
	fwd := []string{}
	cursor := all.ids[0]
	for range len(all.ids) + 1 {
		page := p.page(fmt.Sprintf(`{"after_id":%q,"max_bytes":1}`, cursor))
		fwd = append(fwd, page.ids...)
		if !page.more {
			break
		}
		cursor = page.ids[len(page.ids)-1]
	}
	if !reflect.DeepEqual(fwd, all.ids[1:]) {
		t.Fatalf("forward pages %v, want %v", fwd, all.ids[1:])
	}

	// Edges are empty in their direction; a middle cursor works without a
	// cached page edge.
	if last := p.page(fmt.Sprintf(`{"after_id":%q}`, all.ids[7])); len(last.ids) != 0 || last.more {
		t.Fatalf("after last: %+v", last)
	}
	if first := p.page(fmt.Sprintf(`{"before_id":%q}`, all.ids[0])); len(first.ids) != 0 || first.more {
		t.Fatalf("before first: %+v", first)
	}
	if mid := p.page(fmt.Sprintf(`{"before_id":%q}`, all.ids[5])); !reflect.DeepEqual(mid.ids, all.ids[:5]) || mid.more {
		t.Fatalf("before compaction: %+v", mid)
	}
	if mid := p.page(fmt.Sprintf(`{"after_id":%q}`, all.ids[4])); !reflect.DeepEqual(mid.ids, all.ids[5:]) {
		t.Fatalf("after legacy: %+v", mid)
	}

	foreign := session.Create(t.TempDir(), t.TempDir(), "")
	if err := foreign.Append(historyMessage(core.RoleUser, historyText("elsewhere"))); err != nil {
		t.Fatal(err)
	}
	other := foreign.EntryID(0)
	for _, tc := range []struct{ params, code string }{
		{fmt.Sprintf(`{"before_id":%q}`, other), "not_found"},
		{`{"after_id":"missing"}`, "not_found"},
		{`{"after_id":""}`, "invalid_params"},
		{fmt.Sprintf(`{"before":0,"after_id":%q}`, all.ids[0]), "invalid_params"},
		{fmt.Sprintf(`{"before_id":%q,"after_id":%q}`, all.ids[0], all.ids[1]), "invalid_params"},
	} {
		p.code(p.request("history_page", tc.params), tc.code)
	}
	p.shutdown()

	// After reopening, the same IDs name the same entries.
	p = historyDriver(t, path)
	if again := p.page(`{"max_bytes":262144}`); !reflect.DeepEqual(again.ids, all.ids) {
		t.Fatalf("ids after reopen %v, want %v", again.ids, all.ids)
	}
	if mid := p.page(fmt.Sprintf(`{"after_id":%q}`, all.ids[3])); !reflect.DeepEqual(mid.ids, all.ids[4:]) {
		t.Fatalf("after reopen: %+v", mid)
	}
	p.shutdown()
}

func TestLiveReplyCap(t *testing.T) {
	var l liveReply
	chunk := strings.Repeat("x", maxLiveBytes/2)
	for _, kind := range []core.DeltaKind{core.DeltaThinking, core.DeltaText, core.DeltaText} {
		l.fold(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: kind, Text: chunk}})
	}
	s := l.snapshot()
	if !s.Truncated || len(s.Text)+len(s.Thinking) > maxLiveBytes {
		t.Fatalf("over the cap: truncated %v, %d bytes", s.Truncated, len(s.Text)+len(s.Thinking))
	}
	l.fold(core.Event{Kind: core.EvAssistant})
	if s := l.snapshot(); s.Truncated || s.Text != "" {
		t.Fatal("the next reply inherited the cap")
	}
}

// Records history does not show must not end a page early: a forward page
// skips past them to the next shown entry, or to the end of the log.
func TestHistoryPageSkipsHiddenRecords(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AXON_HOME", home)
	log := session.Create(home, t.TempDir(), "")
	hidden := session.Entry{Kind: session.KindInjected, Text: strings.Repeat("h", 70<<10)}
	record := session.Entry{Kind: session.KindRunRecord, Record: json.RawMessage(`{"advisory":"none"}`)}
	if session.PageBoundary(&record) {
		t.Fatal("run record is a page boundary")
	}
	for _, e := range []session.Entry{
		historyMessage(core.RoleUser, historyText("u1")),
		historyMessage(core.RoleAssistant, historyText("a1")),
		record, hidden,
		historyMessage(core.RoleUser, historyText("u2")),
		hidden, hidden, // trailing records with nothing shown after them
	} {
		if err := log.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	p := historyDriver(t, log.Path())
	all := p.page(`{"max_bytes":262144}`)
	if want := []string{"user:u1", "assistant:a1", "user:u2"}; !reflect.DeepEqual(all.labels, want) || all.more {
		t.Fatalf("whole history: %+v", all)
	}
	for _, budget := range []int{1, 65536} {
		next := p.page(fmt.Sprintf(`{"after_id":%q,"max_bytes":%d}`, all.ids[1], budget))
		if !reflect.DeepEqual(next.ids, all.ids[2:]) || next.more {
			t.Fatalf("budget %d after a1: %+v", budget, next)
		}
		if tail := p.page(fmt.Sprintf(`{"after_id":%q,"max_bytes":%d}`, all.ids[2], budget)); len(tail.ids) != 0 || tail.more {
			t.Fatalf("budget %d after u2: %+v", budget, tail)
		}
		if back := p.page(fmt.Sprintf(`{"before_id":%q,"max_bytes":%d}`, all.ids[2], budget)); len(back.ids) == 0 || back.ids[len(back.ids)-1] != all.ids[1] {
			t.Fatalf("budget %d before u2: %+v", budget, back)
		}
	}
	p.shutdown()
}

// A session with nothing saved pages as empty, and no cursor names an entry.
func TestHistoryPageUnsavedSession(t *testing.T) {
	s := newDriverRuntime(t)
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return s, nil }, nil)
	p.hello()
	for _, params := range []string{`{}`, `{"before":5}`} {
		if r := p.page(params); len(r.ids) != 0 || r.more {
			t.Fatalf("%s: %+v", params, r)
		}
	}
	for _, tc := range []struct{ params, code string }{
		{`{"before_id":"x"}`, "not_found"},
		{`{"after_id":"x"}`, "not_found"},
		{`{"before":-1}`, "invalid_params"},
	} {
		p.code(p.request("history_page", tc.params), tc.code)
	}
	p.shutdown()
}

// A byte cursor reads forward from an offset, and end is the next cursor,
// so that pages read that way cover the history once, in order.
func TestHistoryPageAfterByteCursor(t *testing.T) {
	path := historyLog(t)
	p := historyDriver(t, path)
	all := p.page(`{"max_bytes":262144}`)
	var fwd []string
	var cursor float64
	for range len(all.ids) + 2 {
		r := p.success(p.request("history_page", fmt.Sprintf(`{"after":%d,"max_bytes":1}`, int64(cursor))))
		for _, e := range r["entries"].([]any) {
			fwd = append(fwd, e.(map[string]any)["id"].(string))
		}
		end := r["end"].(float64)
		if end <= cursor {
			t.Fatalf("end %v does not move past %v", end, cursor)
		}
		cursor = end
		if !r["has_more"].(bool) {
			break
		}
	}
	if !reflect.DeepEqual(fwd, all.ids) {
		t.Fatalf("forward pages %v, want %v", fwd, all.ids)
	}
	for _, params := range []string{`{"after":-1}`, `{"after":0,"before":10}`, fmt.Sprintf(`{"after":0,"after_id":%q}`, all.ids[0])} {
		p.code(p.request("history_page", params), "invalid_params")
	}
}
