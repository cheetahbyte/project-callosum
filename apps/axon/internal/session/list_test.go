package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

func assistantWithUsage(text string, u core.Usage) Entry {
	return Entry{Kind: KindMessage, Message: &core.Message{
		Role:   core.RoleAssistant,
		Blocks: []core.Block{{Type: core.BlockText, Text: text}},
		Usage:  &u,
	}}
}

func TestSubagentLogParentEntryAndUsage(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	root := t.TempDir()
	cwd := filepath.Join(root, "work")
	child := Create(root, cwd, "parent-id")
	if child.Parent() != "parent-id" {
		t.Fatalf("Parent() = %q before the first append", child.Parent())
	}
	if err := child.Append(Entry{Kind: KindSubagent, Source: "worker", Text: "do a"}); err != nil {
		t.Fatal(err)
	}
	if err := child.Append(userEntry("TASK-A")); err != nil {
		t.Fatal(err)
	}
	if err := child.Append(assistantWithUsage("one", core.Usage{Input: 10, Output: 2, Cost: 0.5})); err != nil {
		t.Fatal(err)
	}
	if err := child.Append(Entry{Kind: KindSubagent, Source: "other", Text: "second"}); err != nil {
		t.Fatal(err)
	}
	if err := child.Append(assistantWithUsage("two", core.Usage{Input: 5, CacheRead: 3, Output: 1, Cost: 0.25})); err != nil {
		t.Fatal(err)
	}
	want := core.Usage{Input: 15, CacheRead: 3, Output: 3, Cost: 0.75}
	if got := child.Usage(); got != want {
		t.Errorf("Usage() = %+v, want %+v", got, want)
	}
	for _, m := range child.Messages() {
		if m.Role == core.RoleUser && m.Text() != "TASK-A" {
			t.Errorf("the subagent entry was replayed as a message: %+v", m)
		}
	}
	if n := len(child.Messages()); n != 3 {
		t.Errorf("Messages() has %d messages, want 3", n)
	}

	opened, err := Open(child.Path())
	if err != nil {
		t.Fatal(err)
	}
	if opened.Parent() != "parent-id" || opened.Usage() != want || len(opened.Messages()) != 3 {
		t.Errorf("after Open: parent %q, usage %+v, %d messages", opened.Parent(), opened.Usage(), len(opened.Messages()))
	}

	e, ok, err := FindEntry(child.Path(), KindSubagent)
	if err != nil || !ok || e.Source != "worker" || e.Text != "do a" || e.ID == "" {
		t.Errorf("FindEntry = %+v, %v, %v; want the first subagent entry", e, ok, err)
	}
	e, ok, err = FindEntry(child.Path(), KindMessage)
	if err != nil || !ok || e.Message == nil || e.Message.Text() != "TASK-A" {
		t.Errorf("FindEntry(message) = %+v, %v, %v; want the first message", e, ok, err)
	}
	if _, ok, err := FindEntry(child.Path(), KindCompaction); ok || err != nil {
		t.Errorf("FindEntry of a missing kind = %v, %v; want false and no error", ok, err)
	}

	top := Create(root, cwd, "")
	if err := top.Append(userEntry("hi")); err != nil {
		t.Fatal(err)
	}
	if top.Parent() != "" {
		t.Errorf("a top-level session has parent %q", top.Parent())
	}
	if latest, ok := Latest(root, cwd); !ok || latest != top.Path() {
		t.Errorf("Latest = %q, %v; want the top-level session, not the child", latest, ok)
	}
}

func TestFindEntryErrors(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := FindEntry(filepath.Join(dir, "missing.jsonl"), KindSubagent); err == nil {
		t.Errorf("a missing file gave no error")
	}
	bad := filepath.Join(dir, "bad.jsonl")
	if err := os.WriteFile(bad, []byte("not json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := FindEntry(bad, KindSubagent); err == nil {
		t.Errorf("a file without a session header gave no error")
	}
	torn := filepath.Join(dir, "torn.jsonl")
	content := `{"kind":"session","version":1,"id":"x","cwd":"/"}` + "\n" + `{"kind":"subagent","source":"wor`
	if err := os.WriteFile(torn, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := FindEntry(torn, KindSubagent); ok || err != nil {
		t.Errorf("a torn last line = %v, %v; want not found and no error", ok, err)
	}
}

func TestUsageOfEntriesWithoutMessages(t *testing.T) {
	root := t.TempDir()
	l := Create(root, filepath.Join(root, "work"), "")
	for _, e := range []Entry{
		userEntry("go"),
		assistantWithUsage("one", core.Usage{Input: 10, Output: 1, Cost: 0.5}),
		{Kind: KindUsage, Source: "compaction", Usage: &core.Usage{Input: 7, Cost: 0.25}},
		{Kind: KindCompaction, Summary: "SUM", Usage: &core.Usage{Input: 20, Output: 3, Cost: 1}},
		{Kind: KindSubagent, Source: "worker", Text: "do a", Child: "child-id", Usage: &core.Usage{Input: 100, Cost: 2}},
	} {
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	want := core.Usage{Input: 137, Output: 4, Cost: 3.75}
	if got := l.Usage(); got != want {
		t.Errorf("Usage() = %+v, want %+v", got, want)
	}
	opened, err := Open(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := opened.Usage(); got != want {
		t.Errorf("after Open: Usage() = %+v, want %+v", got, want)
	}
}
