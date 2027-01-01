package compact

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/prompt"
	"github.com/cheetahbyte/axon/internal/session"
)

var (
	testSystem = strings.Repeat("s", 800)
	testSpecs  = []core.ToolSpec{{Name: "echo", Description: "Return the text.", Schema: json.RawMessage(`{"type":"object"}`)}}
)

func newTestManager(t *testing.T) (*Manager, *session.Log) {
	t.Helper()
	root := t.TempDir()
	log := session.Create(root, filepath.Join(root, "work"), "")
	return New(Options{
		Log:    log,
		Window: func() int { return 100000 },
		System: func() string { return testSystem },
		Specs:  func() []core.ToolSpec { return testSpecs },
	}), log
}

func appendMsg(t *testing.T, log *session.Log, id string, m core.Message) {
	t.Helper()
	if err := log.Append(session.Entry{Kind: session.KindMessage, ID: id, Message: &m}); err != nil {
		t.Fatal(err)
	}
}

func appendEntry(t *testing.T, log *session.Log, e session.Entry) {
	t.Helper()
	if err := log.Append(e); err != nil {
		t.Fatal(err)
	}
}

// fresh is the character estimate computed without the manager's cache.
func fresh(log *session.Log) int {
	return fixedTokens(testSystem, testSpecs) + sumMessages(log.Messages())
}

func TestCompactionUsesModelSnapshotWindow(t *testing.T) {
	m, _ := newTestManager(t)
	reads := 0
	m.o.Window = func() int {
		reads++
		return 100000
	}
	ctx := context.Background()
	model := agent.Model{ContextWindow: 1}
	if err := m.Before(ctx, model); err != nil {
		t.Fatal(err)
	}
	// No messages to compact, but selecting a cut still needs the window.
	_ = m.Compact(ctx, model, "")
	if reads != 0 {
		t.Errorf("compaction consulted the live window %d times despite a snapshot", reads)
	}
	if err := m.Before(ctx, agent.Model{}); err != nil {
		t.Fatal(err)
	}
	if reads == 0 {
		t.Error("compaction did not consult the live window without a snapshot")
	}
}

func TestManagerEstimates(t *testing.T) {
	m, log := newTestManager(t)
	if got, want := m.Tokens(), fixedTokens(testSystem, testSpecs); got != want {
		t.Errorf("Tokens of an empty log = %d, want the system prompt and tools, %d", got, want)
	}
	specJSON, _ := json.Marshal(testSpecs)
	appendMsg(t, log, "u0", user(400))
	appendMsg(t, log, "a1", callMsg("echo", `{"text":"abcd"}`))
	appendMsg(t, log, "r2", result(400))
	wantChars := 200 + (len(specJSON)+3)/4 + 100 + 5 + 100
	if got := m.chars(m.view()); got != wantChars {
		t.Errorf("character estimate = %d, want %d", got, wantChars)
	}
	if got := m.Tokens(); got != wantChars {
		t.Errorf("Tokens without any usage = %d, want the character estimate %d", got, wantChars)
	}

	appendMsg(t, log, "a3", withUsage(callMsg("echo", `{"text":"abcd"}`), 1000))
	appendMsg(t, log, "r4", result(400))
	if got := m.Tokens(); got != 1100 {
		t.Errorf("Tokens = %d, want the last usage 1,000 + 100 after it", got)
	}
	if got := m.chars(m.view()); got != wantChars+105 {
		t.Errorf("character estimate after two more messages = %d, want %d", got, wantChars+105)
	}

	aborted := withUsage(callMsg("echo", `{}`), 5000)
	aborted.StopReason = core.StopAborted
	appendMsg(t, log, "a5", aborted)
	if got := m.Tokens(); got != 1100+EstimateMessage(aborted) {
		t.Errorf("Tokens trusted an aborted reply's usage: %d", got)
	}

	appendEntry(t, log, session.Entry{Kind: session.KindCollapse, Handles: []string{"r2"}})
	if got, want := m.chars(m.view()), fresh(log); got != want {
		t.Errorf("character estimate after a collapse = %d, want %d: the cached prefix was reused", got, want)
	}
	if got, want := m.Tokens(), fresh(log); got != want {
		t.Errorf("Tokens after a collapse = %d, want the character estimate %d: usage before it is not trusted", got, want)
	}

	appendMsg(t, log, "u6", user(40))
	appendMsg(t, log, "a7", withUsage(text(core.RoleAssistant, "ok"), 3000))
	if got := m.Tokens(); got != 3000 {
		t.Errorf("Tokens with a usage after the collapse = %d, want 3,000", got)
	}

	appendEntry(t, log, session.Entry{Kind: session.KindCompaction, Summary: "SUM", FirstKept: "u6"})
	if got, want := m.chars(m.view()), fresh(log); got != want {
		t.Errorf("character estimate after a compaction = %d, want %d", got, want)
	}
	if got, want := m.Tokens(), fresh(log); got != want {
		t.Errorf("Tokens after a compaction = %d, want the character estimate %d: usage before it is not trusted", got, want)
	}
	appendMsg(t, log, "u8", user(400))
	if got, want := m.chars(m.view()), fresh(log); got != want {
		t.Errorf("character estimate after one more message = %d, want %d", got, want)
	}
	m.mu.Lock()
	n := m.cacheN
	m.mu.Unlock()
	if n != len(log.Messages()) {
		t.Errorf("the cache covers %d messages, want all %d", n, len(log.Messages()))
	}
}

// The status line reads the estimates from the interface goroutine while a
// run appends, collapses, and compacts; run with -race.
func TestManagerEstimatesWhileTheLogChanges(t *testing.T) {
	m, log := newTestManager(t)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			if m.Tokens() <= 0 {
				t.Error("Tokens is not positive")
			}
			m.Breakdown()
		}
	}()
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("e%d", i)
		switch {
		case i%30 == 0:
			appendMsg(t, log, id, withUsage(callMsg("echo", `{"text":"abcd"}`), 100+i))
		case i%3 == 0:
			appendMsg(t, log, id, callMsg("echo", `{"text":"abcd"}`))
		case i%3 == 1:
			appendMsg(t, log, id, result(3000))
		default:
			appendMsg(t, log, id, user(40))
		}
		if i%30 == 29 {
			appendEntry(t, log, session.Entry{Kind: session.KindCollapse, Handles: []string{fmt.Sprintf("e%d", i-27)}})
		}
		if i%100 == 99 {
			appendEntry(t, log, session.Entry{Kind: session.KindCompaction, Summary: "SUM", FirstKept: fmt.Sprintf("e%d", i-5)})
		}
		// The run's own reading, as Before makes it before each request.
		m.chars(m.view())
	}
	close(done)
	wg.Wait()
	if got, want := m.chars(m.view()), fresh(log); got != want {
		t.Errorf("character estimate = %d, want %d", got, want)
	}
}

func TestUserImageCountsInBreakdown(t *testing.T) {
	m, log := newTestManager(t)
	appendMsg(t, log, "u0", core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: "look"}, {Type: core.BlockImage, MIME: "image/png", Blob: "x.png"}}})
	var got int
	for _, c := range m.Breakdown() {
		if c.Name == "User messages" {
			got = c.Tokens
		}
	}
	if want := 1 + imageChars/4; got != want {
		t.Errorf("User messages = %d tokens, want %d: the text and one image", got, want)
	}
}

func TestBreakdownBySource(t *testing.T) {
	m, log := newTestManager(t)
	m.o.SystemParts = func() []prompt.Part {
		return []prompt.Part{{Name: "Base guidance", Text: strings.Repeat("b", 40)}, {Name: "/p/AGENTS.md", Text: strings.Repeat("a", 400)}}
	}
	m.o.Specs = func() []core.ToolSpec {
		return append([]core.ToolSpec{{Name: "big", Description: strings.Repeat("d", 400), Schema: json.RawMessage(`{}`)}}, testSpecs...)
	}
	cats := m.Breakdown()
	sys, tools := cats[0].Parts, cats[1].Parts
	if len(sys) != 2 || sys[0].Name != "/p/AGENTS.md" || sys[0].Tokens != 100 || sys[1].Tokens != 10 {
		t.Errorf("system parts = %+v, want AGENTS.md at 100 tokens, then base at 10", sys)
	}
	if len(tools) != 2 || tools[0].Name != "big" || tools[1].Name != "echo" {
		t.Errorf("tool parts = %+v, want big, then echo", tools)
	}

	if _, ok := m.LastUsage(); ok {
		t.Error("LastUsage reported usage before any reply")
	}
	reply := callMsg("echo", `{}`)
	reply.Usage = &core.Usage{Input: 7, CacheRead: 900, CacheWrite: 50, Output: 3}
	appendMsg(t, log, "a0", reply)
	if u, ok := m.LastUsage(); !ok || u.Input != 7 || u.CacheRead != 900 || u.CacheWrite != 50 {
		t.Errorf("LastUsage = %+v, %v", u, ok)
	}
}

// The system prompt can change between runs (host sections); tool specs are
// serialized once.
func TestFixedTokensFollowSystemSize(t *testing.T) {
	m, _ := newTestManager(t)
	system, specCalls := "abcd", 0
	m.o.System = func() string { return system }
	m.o.Specs = func() []core.ToolSpec { specCalls++; return testSpecs }
	if got, want := m.fixedTokens(), fixedTokens(system, testSpecs); got != want {
		t.Fatalf("fixedTokens = %d, want %d", got, want)
	}
	system = strings.Repeat("x", 4000)
	if got, want := m.fixedTokens(), fixedTokens(system, testSpecs); got != want {
		t.Fatalf("after growth fixedTokens = %d, want %d", got, want)
	}
	if specCalls != 1 {
		t.Fatalf("specs read %d times, want 1", specCalls)
	}
}

// A host session's tools change with set_tools: the estimate follows them.
func TestFixedTokensFollowChangingSpecs(t *testing.T) {
	m, _ := newTestManager(t)
	specs := testSpecs[:1]
	m.o.System, m.o.SpecsChange = nil, true
	m.o.Specs = func() []core.ToolSpec { return specs }
	if got, want := m.fixedTokens(), fixedTokens("", specs); got != want {
		t.Fatalf("fixedTokens = %d, want %d", got, want)
	}
	specs = append(slices.Clone(testSpecs), core.ToolSpec{Name: "big", Description: strings.Repeat("d", 4000)})
	if got, want := m.fixedTokens(), fixedTokens("", specs); got != want {
		t.Fatalf("after set_tools fixedTokens = %d, want %d", got, want)
	}
}
