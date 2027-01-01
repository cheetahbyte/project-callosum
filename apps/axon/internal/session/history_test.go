package session

import (
	"os"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func historyFixture(t *testing.T) (path string, want []string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	l := Create(root, "/work", "")
	add := func(e Entry, label string) {
		t.Helper()
		off, err := l.AppendAt(e)
		if err != nil {
			t.Fatal(err)
		}
		if off <= 0 || off >= l.End() {
			t.Fatalf("offset %d outside the file of %d bytes", off, l.End())
		}
		want = append(want, label)
	}
	msg := func(role core.Role, text string) *core.Message {
		return &core.Message{Role: role, Blocks: []core.Block{{Type: core.BlockText, Text: text}}}
	}
	add(Entry{Kind: KindModelChange, Provider: "p", Model: "m"}, "model")
	for i := 0; i < 40; i++ {
		add(Entry{Kind: KindMessage, Message: msg(core.RoleUser, "user "+strings.Repeat("u", i*50))}, "user")
		call := &core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "reply"}, {Type: core.BlockToolCall, CallID: "c", Name: "bash"}}}
		add(Entry{Kind: KindMessage, Message: call}, "assistant")
		if i%5 == 0 {
			// Not shown: they belong with the call before them.
			add(Entry{Kind: KindInjected, Source: "mode", Mode: ModeReadOnly, Message: msg(core.RoleUser, "mode")}, "hidden")
			add(Entry{Kind: KindCollapse}, "hidden")
		}
		add(Entry{Kind: KindCwd, Path: "/x"}, "cwd")
		res := msg(core.RoleTool, strings.Repeat("r", 300))
		res.CallID = "c"
		add(Entry{Kind: KindMessage, Message: res}, "tool")
		if i == 20 {
			// One line far longer than a block.
			add(Entry{Kind: KindMessage, Message: msg(core.RoleAssistant, strings.Repeat("z", 3*historyBlock))}, "huge")
		}
	}
	// A malformed line and a torn tail are skipped.
	f, err := os.OpenFile(l.Path(), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("{not json\n")
	_ = f.Close()
	l.size += int64(len("{not json\n"))
	add(Entry{Kind: KindMessage, Message: msg(core.RoleUser, "last")}, "last")
	f, _ = os.OpenFile(l.Path(), os.O_WRONLY|os.O_APPEND, 0)
	_, _ = f.WriteString(`{"kind":"message","message":{"role":"user"`)
	_ = f.Close()
	return l.Path(), want
}

func label(e HistoryEntry) string {
	switch {
	case e.Kind == KindModelChange:
		return "model"
	case e.Kind == KindCwd:
		return "cwd"
	case e.Kind == KindInjected || e.Kind == KindCollapse:
		return "hidden"
	case e.Message.Role == core.RoleTool:
		return "tool"
	case e.Message.Role == core.RoleUser && e.Message.Text() == "last":
		return "last"
	case e.Message.Role == core.RoleUser:
		return "user"
	case strings.HasPrefix(e.Message.Text(), "zzz"):
		return "huge"
	}
	return "assistant"
}

func TestHistoryPagesBackwardCoverEveryEntryOnce(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	path, want := historyFixture(t)
	h, err := OpenHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	for _, size := range []int{1, 500, 4096, 1 << 20} {
		var got []string
		end := h.End()
		for end > h.Start() {
			es, start, err := h.Before(end, size)
			if err != nil {
				t.Fatal(err)
			}
			if start >= end {
				t.Fatalf("size %d: no progress at %d", size, end)
			}
			if len(es) > 0 && start > h.Start() && (!PageBoundary(&es[0].Entry) || label(es[0]) == "hidden") {
				t.Fatalf("size %d: page at %d starts with %s", size, start, label(es[0]))
			}
			var page []string
			for i, e := range es {
				if i > 0 && e.Off < es[i-1].End {
					t.Fatalf("entries overlap")
				}
				page = append(page, label(e))
			}
			got = append(page, got...)
			end = start
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("size %d: got %d entries, want %d", size, len(got), len(want))
		}
	}
}

func TestHistoryPagesForwardCoverEveryEntryOnce(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	path, want := historyFixture(t)
	h, err := OpenHistory(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	for _, size := range []int{1, 700, 1 << 20} {
		var got []string
		start := h.Start()
		for start < h.End() {
			es, end, err := h.From(start, h.End(), size)
			if err != nil {
				t.Fatal(err)
			}
			if end <= start {
				t.Fatalf("size %d: no progress at %d", size, start)
			}
			if end < h.End() {
				next, _, _ := h.From(end, h.End(), 1)
				if len(next) > 0 && (!PageBoundary(&next[0].Entry) || label(next[0]) == "hidden") {
					t.Fatalf("size %d: page ends before %s", size, label(next[0]))
				}
			}
			for _, e := range es {
				got = append(got, label(e))
			}
			start = end
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("size %d: got %v", size, got)
		}
	}
}

func TestHistoryFromStopsAtLimit(t *testing.T) {
	path, _ := historyFixture(t)
	h, _ := OpenHistory(path)
	defer func() { _ = h.Close() }()
	all, _, _ := h.From(h.Start(), h.End(), 1<<30)
	limit := all[10].Off
	es, end, err := h.From(h.Start(), limit, 1<<30)
	if err != nil || end != limit || len(es) != 10 {
		t.Fatalf("got %d entries to %d, want 10 to %d (%v)", len(es), end, limit, err)
	}
}

func TestLogEndMatchesOpenAndHistory(t *testing.T) {
	path, _ := historyFixture(t)
	l, err := Open(path) // drops the torn line
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(path)
	if l.End() != fi.Size() {
		t.Fatalf("End %d, file %d", l.End(), fi.Size())
	}
	off, err := l.AppendAt(Entry{Kind: KindCwd, Path: "/y"})
	if err != nil {
		t.Fatal(err)
	}
	h, _ := OpenHistoryAt(path, l.End())
	defer func() { _ = h.Close() }()
	es, _, _ := h.Before(h.End(), 1)
	if len(es) == 0 || es[len(es)-1].Off != off || es[len(es)-1].Path != "/y" {
		t.Fatalf("last entry not at %d", off)
	}
}
