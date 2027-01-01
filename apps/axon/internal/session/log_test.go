package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func userEntry(text string) Entry {
	return Entry{Kind: KindMessage, Message: &core.Message{
		Role:   core.RoleUser,
		Blocks: []core.Block{{Type: core.BlockText, Text: text}},
	}}
}

func newLog(t *testing.T) (*Log, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	return Create(root, filepath.Join(root, "work"), ""), root
}

func appendAll(t *testing.T, l *Log, entries ...Entry) {
	t.Helper()
	for _, e := range entries {
		if err := l.Append(e); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
}

func TestReplayDropsTornLine(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("one"), userEntry("two"), userEntry("three"))

	f, err := os.OpenFile(l.Path(), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"kind":"mess`); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(l.Path())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if got := len(reopened.Messages()); got != 3 {
		t.Fatalf("messages after torn line: got %d, want 3", got)
	}
	appendAll(t, reopened, userEntry("four"))

	again, err := Open(l.Path())
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	msgs := again.Messages()
	if len(msgs) != 4 {
		t.Fatalf("messages after append: got %d, want 4", len(msgs))
	}
	if got := msgs[3].Text(); got != "four" {
		t.Fatalf("last message: got %q, want %q", got, "four")
	}
}

func TestReplaySkipsUnknownKinds(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("one"), Entry{Kind: "future", Text: "later"}, Entry{Kind: KindRunRecord, Record: json.RawMessage(`{"advisory":"none"}`)}, userEntry("two"))

	reopened, err := Open(l.Path())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	msgs := reopened.Messages()
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2", len(msgs))
	}
	if msgs[0].Text() != "one" || msgs[1].Text() != "two" {
		t.Fatalf("got %q and %q", msgs[0].Text(), msgs[1].Text())
	}
}

func TestNothingWrittenBeforeAppend(t *testing.T) {
	l, root := newLog(t)
	if _, err := os.Stat(l.Path()); !os.IsNotExist(err) {
		t.Fatalf("session file exists before Append: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("config root not empty before Append: %v", entries)
	}
}

func assistantCalls(ids ...string) Entry {
	m := &core.Message{Role: core.RoleAssistant}
	for _, id := range ids {
		m.Blocks = append(m.Blocks, core.Block{Type: core.BlockToolCall, CallID: id, Name: "t", Args: []byte(`{}`)})
	}
	return Entry{Kind: KindMessage, Message: m}
}

func toolResult(id, text string) Entry {
	return Entry{Kind: KindMessage, Message: &core.Message{
		Role: core.RoleTool, CallID: id, ToolName: "t",
		Blocks: []core.Block{{Type: core.BlockText, Text: text}},
	}}
}

func TestReplayAnswersDanglingCalls(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l,
		userEntry("one"),
		assistantCalls("a", "b"),
		toolResult("a", "done"),
		userEntry("two"),
		assistantCalls("c"),
	)
	reopened, err := Open(l.Path())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var got []string
	for _, m := range reopened.Messages() {
		got = append(got, string(m.Role)+":"+m.CallID+":"+m.Text())
	}
	want := []string{
		"user::one", "assistant::", "tool:a:done", "tool:b:" + UnknownOutcomeText,
		"user::two", "assistant::", "tool:c:" + UnknownOutcomeText,
	}
	if len(got) != len(want) {
		t.Fatalf("messages = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("messages = %q, want %q", got, want)
		}
	}
}

func TestReplayDistinguishesMissingOutcomeFromRecordedAbort(t *testing.T) {
	l, _ := newLog(t)
	aborted := toolResult("cancelled", AbortedText)
	aborted.Message.IsError = true
	appendAll(t, l, userEntry("go"), assistantCalls("cancelled", "missing"), aborted)
	r := reopen(t, l)
	msgs := r.Messages()
	if len(msgs) != 4 || msgs[2].Text() != AbortedText || r.EntryID(2) == "" {
		t.Fatalf("recorded cancellation changed: %+v", msgs)
	}
	if m := msgs[3]; m.CallID != "missing" || !m.IsError || !strings.Contains(m.Text(), "unknown") || r.EntryID(3) != "" {
		t.Fatalf("want an in-memory error with unknown outcome, got %+v", m)
	}
}

func TestResultsWrittenOutOfOrderKeepCallOrder(t *testing.T) {
	summary := func(l *Log) []string {
		var got []string
		for i, m := range l.Messages() {
			got = append(got, fmt.Sprintf("%s:%s:%s:%t", m.Role, m.CallID, m.Text(), l.EntryID(i) != ""))
		}
		return got
	}
	l, _ := newLog(t)
	appendAll(t, l, userEntry("go"), assistantCalls("a", "b", "c"), toolResult("c", "third"))

	// Only c is saved: a and b are unknown, and c keeps its place and entry.
	r := reopen(t, l)
	want := []string{"user::go:true", "assistant:::true", "tool:a:" + UnknownOutcomeText + ":false", "tool:b:" + UnknownOutcomeText + ":false", "tool:c:third:true"}
	if got := summary(r); !reflect.DeepEqual(got, want) || !r.Interrupted() {
		t.Fatalf("reopened mid-batch = %q, interrupted %v\nwant %q", got, r.Interrupted(), want)
	}

	// The live log holds c back until a and b are in.
	if got := summary(l); len(got) != 2 {
		t.Fatalf("live log shows results before earlier calls ended: %q", got)
	}
	appendAll(t, l, toolResult("a", "first"), toolResult("b", "second"))
	want = []string{"user::go:true", "assistant:::true", "tool:a:first:true", "tool:b:second:true", "tool:c:third:true"}
	if got, again := summary(l), summary(reopen(t, l)); !reflect.DeepEqual(got, want) || !reflect.DeepEqual(again, want) {
		t.Fatalf("live %q\nreopened %q\nwant %q", got, again, want)
	}
}

func TestReplayRestoresModel(t *testing.T) {
	l, _ := newLog(t)
	if _, _, _, ok := l.Model(); ok {
		t.Fatal("Model ok on a log without model_change")
	}
	appendAll(t, l,
		Entry{Kind: KindModelChange, Provider: "p1", Model: "m1", Thinking: "low"},
		userEntry("hi"),
		Entry{Kind: KindModelChange, Provider: "p2", Model: "m2", Thinking: "high"},
	)

	reopened, err := Open(l.Path())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	p, m, th, ok := reopened.Model()
	if !ok || p != "p2" || m != "m2" || th != "high" {
		t.Fatalf("Model: got %q %q %q %v", p, m, th, ok)
	}

	plain, _ := newLog(t)
	appendAll(t, plain, userEntry("hi"))
	reopened, err = Open(plain.Path())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, _, _, ok := reopened.Model(); ok {
		t.Fatal("Model ok on a log without model_change after Open")
	}
}

func TestReplayWorkingDir(t *testing.T) {
	_, root := newLog(t)
	l := Create(root, "/s", "")
	if got := l.WorkingDir(); got != "/s" {
		t.Fatalf("WorkingDir = %q, want /s", got)
	}
	appendAll(t, l, userEntry("hi"))
	l = reopen(t, l)
	if got := l.WorkingDir(); got != "/s" {
		t.Fatalf("reopened WorkingDir without cwd = %q, want /s", got)
	}
	appendAll(t, l, Entry{Kind: KindCwd, Path: "/a"})
	if got := l.WorkingDir(); got != "/a" {
		t.Fatalf("WorkingDir = %q, want /a", got)
	}
	appendAll(t, l,
		assistantCalls("pending"),
		Entry{Kind: KindCwd, Path: "/b"},
		toolResult("pending", "done"),
		Entry{Kind: KindInjected, Source: "cwd", Text: "rules", Paths: []string{"/b/AGENTS.md"}},
	)
	for _, lg := range []*Log{l, reopen(t, l)} {
		if got := lg.WorkingDir(); got != "/b" {
			t.Fatalf("WorkingDir = %q, want /b", got)
		}
		if got := lg.Cwd(); got != "/s" {
			t.Fatalf("Cwd = %q, want /s", got)
		}
		if got := lg.ContextPaths(); !reflect.DeepEqual(got, []string{"/b/AGENTS.md"}) {
			t.Fatalf("ContextPaths = %q", got)
		}
		msgs := lg.Messages()
		if len(msgs) != 4 || msgs[2].CallID != "pending" || msgs[2].Text() != "done" {
			t.Fatalf("messages = %+v, want only the real result", msgs)
		}
		for _, m := range msgs {
			if m.Role == core.RoleTool && m.Text() == UnknownOutcomeText {
				t.Fatal("cwd answered a dangling call")
			}
		}
	}
}

func TestReplayCompactionWorkdir(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	l, _ := newLog(t)
	keptPaths := []string{"/kept/AGENTS.md", "/kept/AGENTS.md"}
	appendAll(t, l,
		Entry{Kind: KindInjected, Text: "old rules", Paths: []string{"/a/AGENTS.md"}},
		Entry{Kind: KindInjected, ID: "kept", Text: "kept rules", Paths: keptPaths},
		userEntry("tail"),
		Entry{
			Kind: KindCompaction, Summary: "SUM", FirstKept: "kept",
			HookContext: []string{"h"}, WorkdirContext: []string{"note", "files"},
			WorkdirPaths: []string{"/b/AGENTS.md"},
		},
	)
	for _, lg := range []*Log{l, reopen(t, l)} {
		var got []string
		for i, m := range lg.Messages() {
			got = append(got, m.Text())
			if m.Role != core.RoleUser || lg.Injected(i) != (i < 5) {
				t.Fatalf("message %d: role %q, Injected %v", i, m.Role, lg.Injected(i))
			}
		}
		want := []string{SummaryPrefix + "SUM" + SummarySuffix, "h", "note", "files", "kept rules", "tail"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("messages = %q, want %q", got, want)
		}
		if got := lg.ContextPaths(); !reflect.DeepEqual(got, []string{"/kept/AGENTS.md", "/b/AGENTS.md"}) {
			t.Fatalf("ContextPaths = %q", got)
		}
		if got := lg.InjectedPaths(4); !reflect.DeepEqual(got, keptPaths) {
			t.Fatalf("InjectedPaths(4) = %q, want %q", got, keptPaths)
		}
		for _, i := range []int{-1, 0, 1, 2, 3, 5, 6} {
			if got := lg.InjectedPaths(i); got != nil {
				t.Fatalf("InjectedPaths(%d) = %q, want nil", i, got)
			}
		}
		if lg.SinceCompaction() != 6 || lg.EntryID(4) != "kept" {
			t.Fatalf("SinceCompaction = %d, EntryID(4) = %q", lg.SinceCompaction(), lg.EntryID(4))
		}
	}
	appendAll(t, l, Entry{
		Kind: KindCompaction, Summary: "NEXT", WorkdirContext: []string{"new note"},
		WorkdirPaths: []string{"/c/AGENTS.md"},
	})
	for _, lg := range []*Log{l, reopen(t, l)} {
		var got []string
		for _, m := range lg.Messages() {
			got = append(got, m.Text())
		}
		want := []string{SummaryPrefix + "NEXT" + SummarySuffix, "new note", "kept rules", "tail"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("second compaction messages = %q, want %q", got, want)
		}
		if got := lg.ContextPaths(); !reflect.DeepEqual(got, []string{"/kept/AGENTS.md", "/c/AGENTS.md"}) {
			t.Fatalf("second compaction ContextPaths = %q", got)
		}
		if got := lg.InjectedPaths(2); !reflect.DeepEqual(got, keptPaths) {
			t.Fatalf("second compaction InjectedPaths(2) = %q", got)
		}
	}
}

func withID(id string, e Entry) Entry {
	e.ID = id
	return e
}

func callEntry(id, callID string, input int) Entry {
	e := assistantCalls(callID)
	e.ID = id
	e.Message.Usage = &core.Usage{Input: input}
	return e
}

func reopen(t *testing.T, l *Log) *Log {
	t.Helper()
	r, err := Open(l.Path())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return r
}

func TestReplayCollapse(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	big := "first line of output\n" + strings.Repeat("x", 5120-len("first line of output\n"))
	for _, replay := range []bool{false, true} {
		l, _ := newLog(t)
		appendAll(t, l,
			userEntry("go"),
			assistantCalls("a", "b"),
			withID("r-a", toolResult("a", big)),
			withID("r-b", toolResult("b", "small text")),
			Entry{Kind: KindCollapse, Handles: []string{"r-a"}, TokensBefore: 2000, TokensAfter: 100},
		)
		if replay {
			l = reopen(t, l)
		}
		msgs := l.Messages()
		orig := core.Message{Role: core.RoleTool, CallID: "a", ToolName: "t", Blocks: []core.Block{{Type: core.BlockText, Text: big}}}
		want := Stub(orig, "r-a")
		if len(msgs[2].Blocks) != 1 || msgs[2].Blocks[0].Type != core.BlockText || msgs[2].Blocks[0].Text != want {
			t.Fatalf("replay %v: message 2 = %+v, want the stub %q", replay, msgs[2].Blocks, want)
		}
		prefix := `[Tool result collapsed to save context: t, 5.0KB. Call context_recall with handle "r-a" to see the full output.]`
		if !strings.HasPrefix(want, prefix) || !strings.HasSuffix(want, "]\nfirst line of output") {
			t.Fatalf("stub = %q", want)
		}
		if msgs[2].CallID != "a" || msgs[2].Role != core.RoleTool {
			t.Fatalf("stub lost its call: %+v", msgs[2])
		}
		if !l.Collapsed(2) || l.Collapsed(3) {
			t.Fatalf("Collapsed(2) = %v, Collapsed(3) = %v", l.Collapsed(2), l.Collapsed(3))
		}
		if msgs[3].Text() != "small text" {
			t.Fatalf("message 3 = %q", msgs[3].Text())
		}
		if l.EntryID(2) != "r-a" || l.EntryID(3) != "r-b" {
			t.Fatalf("EntryID = %q, %q", l.EntryID(2), l.EntryID(3))
		}
		if c, ok := l.LastCollapse(); !ok || len(c.Handles) != 1 || c.TokensAfter != 100 {
			t.Fatalf("LastCollapse = %+v, %v", c, ok)
		}
		if l.SinceCollapse() != 4 {
			t.Fatalf("SinceCollapse = %d, want 4", l.SinceCollapse())
		}
	}
}

func TestStubOfEmptyFirstLineAndImage(t *testing.T) {
	m := core.Message{Role: core.RoleTool, ToolName: "read", Blocks: []core.Block{
		{Type: core.BlockText, Text: "\nsecond"},
		{Type: core.BlockImage, MIME: "image/png", Blob: "x.png"},
	}}
	got := Stub(m, "h")
	want := `[Tool result collapsed to save context: read, 4.7KB. Call context_recall with handle "h" to see the full output.]`
	if got != want {
		t.Fatalf("Stub = %q, want %q", got, want)
	}
	long := core.Message{Role: core.RoleTool, ToolName: "t", Blocks: []core.Block{{Type: core.BlockText, Text: strings.Repeat("é", 300)}}}
	if line := strings.SplitN(Stub(long, "h"), "\n", 2)[1]; line != strings.Repeat("é", 200) {
		t.Fatalf("first line cut to %d characters", len([]rune(line)))
	}
}

func TestReplayCollapseIsStable(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l,
		userEntry("go"),
		assistantCalls("a", "b"),
		toolResult("a", strings.Repeat("y", 3000)),
		toolResult("b", "z"),
	)
	appendAll(t, l, Entry{Kind: KindCollapse, Handles: []string{l.EntryID(2), "unknown"}})
	live := l.Messages()
	if !l.Collapsed(2) {
		t.Fatal("collapse did not apply")
	}
	replayed := reopen(t, l).Messages()
	if !reflect.DeepEqual(live, replayed) {
		t.Fatalf("live and replayed messages differ:\n%+v\n%+v", live, replayed)
	}
}

func TestMessagesSnapshotUnchangedByCollapse(t *testing.T) {
	l, _ := newLog(t)
	original := strings.Repeat("o", 3000)
	appendAll(t, l,
		userEntry("go"),
		assistantCalls("a"),
		toolResult("a", original),
		userEntry("next"),
	)
	before := l.Messages()
	appendAll(t, l, Entry{Kind: KindCollapse, Handles: []string{l.EntryID(2)}})
	if before[2].Text() != original {
		t.Fatalf("snapshot changed by collapse: %q", before[2].Text())
	}
	if l.Messages()[2].Text() == original {
		t.Fatal("collapse did not apply")
	}
	snap := l.Messages()
	saved := append([]core.Message(nil), snap...)
	appendAll(t, l, Entry{Kind: KindCompaction, Summary: "S", FirstKept: l.EntryID(3)})
	if !reflect.DeepEqual(snap, saved) {
		t.Fatal("snapshot changed by compaction")
	}
	if got := l.Messages(); len(got) != 2 || got[1].Text() != "next" {
		t.Fatalf("after compaction: %d messages", len(got))
	}
}

// compactionFixture appends ten messages, 0 to 9, and returns their entry ids.
func compactionFixture(t *testing.T, l *Log) []string {
	t.Helper()
	ids := []string{"m0", "m1", "m2", "m3", "m4", "m5", "m6", "m7", "m8", "m9"}
	appendAll(t, l,
		withID(ids[0], userEntry("u0")),
		callEntry(ids[1], "c1", 10),
		withID(ids[2], toolResult("c1", "r1")),
		withID(ids[3], userEntry("u3")),
		callEntry(ids[4], "c4", 20),
		withID(ids[5], toolResult("c4", "r4")),
		callEntry(ids[6], "c6", 30),
		withID(ids[7], toolResult("c6", "r6")),
		withID(ids[8], userEntry("u8")),
		withID(ids[9], assistantWithUsage("a9", core.Usage{Input: 40})),
	)
	return ids
}

func TestReplayCompaction(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, replay := range []bool{false, true} {
		l, _ := newLog(t)
		ids := compactionFixture(t, l)
		appendAll(t, l, Entry{Kind: KindCompaction, Summary: "SUM", FirstKept: ids[6], HookContext: []string{"CTX"}, TokensBefore: 99})
		if replay {
			l = reopen(t, l)
		}
		var got []string
		for _, m := range l.Messages() {
			got = append(got, string(m.Role)+":"+m.CallID+":"+m.Text())
		}
		want := []string{
			"user::" + SummaryPrefix + "SUM" + SummarySuffix, "user::CTX",
			"assistant::", "tool:c6:r6", "user::u8", "assistant::a9",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("replay %v: messages = %q, want %q", replay, got, want)
		}
		if !l.Injected(0) || !l.Injected(1) || l.Injected(2) || l.Injected(4) {
			t.Fatalf("Injected = %v %v %v %v", l.Injected(0), l.Injected(1), l.Injected(2), l.Injected(4))
		}
		if l.EntryID(0) != "" || l.EntryID(1) != "" || l.EntryID(2) != ids[6] || l.EntryID(5) != ids[9] {
			t.Fatalf("EntryID = %q %q %q %q", l.EntryID(0), l.EntryID(1), l.EntryID(2), l.EntryID(5))
		}
		if l.SinceCompaction() != 6 {
			t.Fatalf("SinceCompaction = %d, want 6", l.SinceCompaction())
		}
		if c, ok := l.LastCompaction(); !ok || c.Summary != "SUM" || c.FirstKept != ids[6] || c.TokensBefore != 99 {
			t.Fatalf("LastCompaction = %+v, %v", c, ok)
		}
		if u := l.Usage(); u.Input != 100 {
			t.Fatalf("Usage().Input = %d, want 100 (dropped messages included)", u.Input)
		}
		appendAll(t, l, userEntry("later"))
		if l.SinceCompaction() != 6 || len(l.Messages()) != 7 {
			t.Fatalf("after one more append: SinceCompaction %d, %d messages", l.SinceCompaction(), len(l.Messages()))
		}
		if l.Injected(6) {
			t.Fatal("the appended user message is marked injected")
		}
	}
}

func TestReplaySecondCompaction(t *testing.T) {
	l, _ := newLog(t)
	ids := compactionFixture(t, l)
	appendAll(t, l,
		Entry{Kind: KindCompaction, Summary: "ONE", FirstKept: ids[3], HookContext: []string{"H1", "H2"}},
		Entry{Kind: KindCollapse, Handles: []string{ids[7]}},
	)
	if _, ok := l.LastCollapse(); !ok || l.SinceCollapse() != 10 {
		t.Fatalf("LastCollapse after the first compaction: %v, SinceCollapse %d", ok, l.SinceCollapse())
	}
	appendAll(t, l, Entry{Kind: KindCompaction, Summary: "TWO", FirstKept: ids[6]})
	for _, lg := range []*Log{l, reopen(t, l)} {
		msgs := lg.Messages()
		if len(msgs) != 5 || msgs[0].Text() != SummaryPrefix+"TWO"+SummarySuffix || lg.EntryID(1) != ids[6] {
			t.Fatalf("messages = %d, first %q", len(msgs), msgs[0].Text())
		}
		if !lg.Collapsed(2) || lg.Collapsed(1) {
			t.Fatalf("collapse marks not carried: %v %v", lg.Collapsed(1), lg.Collapsed(2))
		}
		if _, ok := lg.LastCollapse(); ok || lg.SinceCollapse() != 0 {
			t.Fatal("LastCollapse reports a collapse from before the latest compaction")
		}
		if lg.SinceCompaction() != 5 {
			t.Fatalf("SinceCompaction = %d", lg.SinceCompaction())
		}
	}
}

func TestReplayCompactionKeepsPairs(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	l, _ := newLog(t)
	ids := compactionFixture(t, l)
	appendAll(t, l, Entry{Kind: KindCompaction, Summary: "S", FirstKept: ids[4]})
	for _, lg := range []*Log{l, reopen(t, l)} {
		calls := map[string]bool{}
		tools := 0
		for i, m := range lg.Messages() {
			switch m.Role {
			case core.RoleAssistant:
				calls = map[string]bool{}
				for _, b := range m.Blocks {
					if b.Type == core.BlockToolCall {
						calls[b.CallID] = true
					}
				}
			case core.RoleTool:
				tools++
				if !calls[m.CallID] {
					t.Fatalf("message %d: result for %q without its call before it", i, m.CallID)
				}
			case core.RoleUser:
				calls = map[string]bool{}
			}
		}
		if tools != 2 {
			t.Fatalf("%d tool results kept, want 2", tools)
		}
	}
}

func TestRecallAfterCollapseAndCompaction(t *testing.T) {
	l, _ := newLog(t)
	ids := compactionFixture(t, l)
	appendAll(t, l,
		Entry{Kind: KindCollapse, Handles: []string{ids[2], ids[7]}},
		Entry{Kind: KindCompaction, Summary: "S", FirstKept: ids[6]},
	)
	for _, lg := range []*Log{l, reopen(t, l)} {
		m, ok, err := lg.Recall(ids[2])
		if err != nil || !ok || m.Text() != "r1" || m.CallID != "c1" || m.Role != core.RoleTool {
			t.Fatalf("Recall(%s) = %+v, %v, %v", ids[2], m, ok, err)
		}
		if m, ok, err := lg.Recall(ids[7]); err != nil || !ok || m.Text() != "r6" {
			t.Fatalf("Recall of a kept collapsed result = %+v, %v, %v", m, ok, err)
		}
		if !lg.Collapsed(2) || lg.Messages()[2].Text() == "r6" {
			t.Fatal("kept result lost its collapse")
		}
		if _, ok, err := lg.Recall("nope"); ok || err != nil {
			t.Fatalf("Recall(nope) = %v, %v", ok, err)
		}
		if _, ok, err := lg.Recall(ids[0]); ok || err != nil {
			t.Fatalf("Recall of a user message = %v, %v", ok, err)
		}
	}
	empty, _ := newLog(t)
	if _, ok, err := empty.Recall("x"); ok || err != nil {
		t.Fatalf("Recall before the file exists = %v, %v", ok, err)
	}
}

func TestReplayDanglingCallsAfterCompaction(t *testing.T) {
	l, _ := newLog(t)
	ids := compactionFixture(t, l)
	appendAll(t, l,
		Entry{Kind: KindCompaction, Summary: "S", FirstKept: ids[8]},
		assistantCalls("late"),
	)
	r := reopen(t, l)
	msgs := r.Messages()
	last := msgs[len(msgs)-1]
	if last.Role != core.RoleTool || last.CallID != "late" || last.Text() != UnknownOutcomeText || r.EntryID(len(msgs)-1) != "" {
		t.Fatalf("last message = %+v", last)
	}

	// Killed between a call and its result, resumed, then compacted with the
	// call kept: the in-memory result stays right after its call.
	l2, _ := newLog(t)
	appendAll(t, l2, userEntry("go"), withID("asst", assistantCalls("x")))
	r2 := reopen(t, l2)
	appendAll(t, r2, Entry{Kind: KindCompaction, Summary: "S", FirstKept: "asst"})
	live := r2.Messages()
	again := reopen(t, r2).Messages()
	if !reflect.DeepEqual(live, again) || len(live) != 3 || live[2].Text() != UnknownOutcomeText {
		t.Fatalf("live %+v\nreplayed %+v", live, again)
	}
}

func TestEntryIDsAreSixteenHex(t *testing.T) {
	l, _ := newLog(t)
	appendAll(t, l, userEntry("hi"))
	if id := l.EntryID(0); !regexp.MustCompile(`^[0-9a-f]{16}$`).MatchString(id) {
		t.Fatalf("entry id %q is not 16 lowercase hex digits", id)
	}

	old, _ := newLog(t)
	appendAll(t, old,
		withID("1a2b3c4d", userEntry("go")),
		withID("5e6f7a8b", assistantCalls("c")),
		withID("9c0d1e2f", toolResult("c", strings.Repeat("q", 3000))),
		withID("3a4b5c6d", Entry{Kind: KindCollapse, Handles: []string{"9c0d1e2f"}}),
	)
	r := reopen(t, old)
	if !r.Collapsed(2) || r.EntryID(2) != "9c0d1e2f" {
		t.Fatalf("8-digit handle: Collapsed %v, EntryID %q", r.Collapsed(2), r.EntryID(2))
	}
	if m, ok, err := r.Recall("9c0d1e2f"); !ok || err != nil || len(m.Text()) != 3000 {
		t.Fatalf("Recall of an 8-digit handle = %v, %v", ok, err)
	}
}

func TestCompactionWithMissingFirstKept(t *testing.T) {
	l, _ := newLog(t)
	compactionFixture(t, l)
	appendAll(t, l, Entry{Kind: KindCompaction, Summary: "S", FirstKept: "nope"})
	for _, lg := range []*Log{l, reopen(t, l)} {
		msgs := lg.Messages()
		if len(msgs) != 11 || msgs[0].Text() != SummaryPrefix+"S"+SummarySuffix || msgs[1].Text() != "u0" {
			t.Fatalf("%d messages, first %q", len(msgs), msgs[0].Text())
		}
	}
	appendAll(t, l, Entry{Kind: KindCompaction, Summary: "T", FirstKept: "nope"})
	if msgs := l.Messages(); len(msgs) != 11 || msgs[0].Text() != SummaryPrefix+"T"+SummarySuffix || msgs[1].Text() != "u0" {
		t.Fatalf("second missing FirstKept: %d messages, first two %q %q", len(msgs), msgs[0].Text(), msgs[1].Text())
	}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

func TestStoreSurvivesReopen(t *testing.T) {
	l, _ := newLog(t)
	if err := l.Store(context.Background(), map[string]json.RawMessage{"b": raw(`{"n":2}`), "a": raw(`"x"`)}); err != nil {
		t.Fatal(err)
	}
	if v, ok := l.Stored("a"); !ok || string(v) != `"x"` {
		t.Fatalf("Stored(a) = %s, %v", v, ok)
	}
	r := reopen(t, l)
	if v, ok := r.Stored("b"); !ok || string(v) != `{"n":2}` {
		t.Fatalf("after reopen Stored(b) = %s, %v", v, ok)
	}
	if _, ok := r.Stored("missing"); ok {
		t.Fatal("Stored(missing) reported present")
	}
	if r.StoredSize() != len(`{"n":2}`)+len(`"x"`) {
		t.Fatalf("StoredSize = %d", r.StoredSize())
	}
	data, err := os.ReadFile(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	if ia, ib := strings.Index(string(data), `"key":"a"`), strings.Index(string(data), `"key":"b"`); ia < 0 || ia > ib {
		t.Fatalf("entries not in key order:\n%s", data)
	}
}

func TestStoreLastWriteWins(t *testing.T) {
	for _, replay := range []bool{false, true} {
		l, _ := newLog(t)
		appendAll(t, l,
			Entry{Kind: KindStore, Key: "k", Value: raw(`"first value"`)},
			Entry{Kind: KindStore, Key: "k", Value: raw(`2`)},
		)
		if replay {
			l = reopen(t, l)
		}
		if v, _ := l.Stored("k"); string(v) != "2" {
			t.Fatalf("replay %v: Stored(k) = %s", replay, v)
		}
		if l.StoredSize() != 1 {
			t.Fatalf("replay %v: StoredSize = %d, want 1", replay, l.StoredSize())
		}
	}
}

func TestStoreSurvivesCompaction(t *testing.T) {
	for _, replay := range []bool{false, true} {
		l, _ := newLog(t)
		appendAll(t, l, Entry{Kind: KindStore, Key: "k", Value: raw(`{"n":1}`)})
		ids := compactionFixture(t, l)
		appendAll(t, l, Entry{Kind: KindCompaction, Summary: "SUM", FirstKept: ids[6]})
		if replay {
			l = reopen(t, l)
		}
		if v, ok := l.Stored("k"); !ok || string(v) != `{"n":1}` {
			t.Fatalf("replay %v: Stored(k) = %s, %v", replay, v, ok)
		}
	}
}

func TestTelemetryEntriesSkippedOnReplayAndRoundTrip(t *testing.T) {
	l, _ := newLog(t)
	okVal := true
	u := userEntry("hi")
	u.TraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	u.SpanID = "00f067aa0ba902b7"
	appendAll(t, l,
		u,
		Entry{
			Kind:         KindRetry,
			Provider:     "openai",
			Model:        "gpt-5",
			Text:         "rate limited",
			ElapsedMS:    2000,
			TraceID:      u.TraceID,
			SpanID:       "1111111111111111",
			ParentSpanID: u.SpanID,
		},
		Entry{
			Kind:         KindToolNested,
			Source:       "call_1",
			Path:         "call_1.1",
			Text:         "read",
			Passed:       &okVal,
			ElapsedMS:    12,
			TraceID:      u.TraceID,
			SpanID:       "2222222222222222",
			ParentSpanID: u.SpanID,
		},
	)
	if PageBoundary(&Entry{Kind: KindRetry}) || PageBoundary(&Entry{Kind: KindToolNested}) {
		t.Fatal("telemetry entries must not be page boundaries")
	}
	replayed := reopen(t, l)
	if got := len(replayed.Messages()); got != 1 {
		t.Fatalf("replayed Messages = %d, want 1", got)
	}
	h, err := OpenHistory(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	entries, _, err := h.Before(h.End(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("history entries = %d, want 3", len(entries))
	}
	if entries[0].TraceID != u.TraceID || entries[1].Kind != KindRetry || entries[2].Kind != KindToolNested || entries[2].ElapsedMS != 12 {
		t.Fatalf("unexpected round-tripped entries: %+v", entries)
	}
}
