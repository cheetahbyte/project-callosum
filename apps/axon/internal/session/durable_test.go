package session

import (
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
)

// interruptedLog saves a user prompt and a reply calling each of names, with
// call ids c0, c1, and so on, then runs extra against the log.
func interruptedLog(t *testing.T, names []string, extra func(l *Log)) *Log {
	t.Helper()
	l := Create(t.TempDir(), t.TempDir(), "")
	user := textMessage("go")
	if err := l.Append(Entry{Kind: KindMessage, Message: &user}); err != nil {
		t.Fatal(err)
	}
	reply := core.Message{Role: core.RoleAssistant}
	for i, n := range names {
		reply.Blocks = append(reply.Blocks, core.Block{Type: core.BlockToolCall, CallID: "c" + string(rune('0'+i)), Name: n})
	}
	if err := l.Append(Entry{Kind: KindMessage, Message: &reply}); err != nil {
		t.Fatal(err)
	}
	extra(l)
	return l
}

func intent(t *testing.T, l *Log, call string, replay bool) {
	t.Helper()
	if err := l.AppendDurable(Entry{Kind: KindToolIntent, CallID: call, Text: "tool", Replay: replay}); err != nil {
		t.Fatal(err)
	}
}

func result(t *testing.T, l *Log, call, text string) {
	t.Helper()
	m := core.Message{Role: core.RoleTool, CallID: call, Blocks: []core.Block{{Type: core.BlockText, Text: text}}}
	if err := l.AppendDurable(Entry{Kind: KindMessage, Message: &m}); err != nil {
		t.Fatal(err)
	}
}

func callIDs(calls []core.Block) []string {
	var ids []string
	for _, c := range calls {
		ids = append(ids, c.CallID)
	}
	return ids
}

func TestReopenKeepsOnlySavedReplaySafeCallsForReplay(t *testing.T) {
	l := interruptedLog(t, []string{"read", "bash", "read", "read", "edit"}, func(l *Log) {
		intent(t, l, "c0", true)  // safe, no result: replay
		intent(t, l, "c1", false) // unsafe, no result: unknown
		intent(t, l, "c2", true)  // safe with a result: keep the result
		result(t, l, "c2", "two")
		// c3 has no intent, as in a log from before intents: unknown
		intent(t, l, "c4", false)
		result(t, l, "c4", "four")
	})
	r := reopen(t, l)
	if !r.Interrupted() || r.Aborted() {
		t.Fatalf("interrupted %v, aborted %v; want interrupted only", r.Interrupted(), r.Aborted())
	}
	if got := callIDs(r.Replays()); !reflect.DeepEqual(got, []string{"c0"}) {
		t.Fatalf("Replays = %q, want only c0", got)
	}
	// c0 waits for its replay, so no result is in context yet, and the
	// later results wait behind it in call order.
	for _, m := range r.Messages() {
		if m.Role == core.RoleTool {
			t.Fatalf("result %s in context before c0 was answered", m.CallID)
		}
	}
	result(t, r, "c0", "zero")
	want := []string{"c0:zero", "c1:" + UnknownOutcomeText, "c2:two", "c3:" + UnknownOutcomeText, "c4:four"}
	if got := toolTexts(r.Messages()); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the replay: %q, want %q", got, want)
	}
	if got := toolTexts(reopen(t, r).Messages()); !reflect.DeepEqual(got, want) {
		t.Fatalf("reopened after the replay: %q, want %q", got, want)
	}
}

func toolTexts(msgs []core.Message) []string {
	var out []string
	for _, m := range msgs {
		if m.Role == core.RoleTool {
			out = append(out, m.CallID+":"+m.Text())
		}
	}
	return out
}

func TestReplayAttemptsAreBoundedAcrossRestarts(t *testing.T) {
	l := interruptedLog(t, []string{"read"}, func(l *Log) { intent(t, l, "c0", true) })
	for attempt := 2; attempt <= MaxToolAttempts; attempt++ {
		r := reopen(t, l)
		if got := callIDs(r.Replays()); !reflect.DeepEqual(got, []string{"c0"}) {
			t.Fatalf("before attempt %d: Replays = %q, want c0", attempt, got)
		}
		intent(t, r, "c0", true) // the replay starts, then the process dies
	}
	r := reopen(t, l)
	if got := r.Replays(); len(got) != 0 {
		t.Fatalf("after %d attempts Replays = %q, want none", MaxToolAttempts, callIDs(got))
	}
	if got := toolTexts(r.Messages()); !reflect.DeepEqual(got, []string{"c0:" + UnknownOutcomeText}) {
		t.Fatalf("exhausted call: %q, want an unknown outcome", got)
	}
}

func TestStopEntryTellsAbortFromInterruption(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, tc := range []struct {
		reason      string
		interrupted bool
	}{{StopAborted, false}, {StopInterrupted, true}} {
		t.Run(tc.reason, func(t *testing.T) {
			l := interruptedLog(t, []string{"read"}, func(l *Log) {
				intent(t, l, "c0", true)
				result(t, l, "c0", AbortedText)
				if err := l.MarkStopped(tc.reason); err != nil {
					t.Fatal(err)
				}
			})
			if l.Aborted() != (tc.reason == StopAborted) {
				t.Fatalf("live Aborted = %v", l.Aborted())
			}
			r := reopen(t, l)
			if r.Interrupted() != tc.interrupted || r.Aborted() != !tc.interrupted {
				t.Fatalf("reopened: interrupted %v, aborted %v", r.Interrupted(), r.Aborted())
			}
			if len(r.Replays()) != 0 {
				t.Fatalf("Replays = %q after a saved result", callIDs(r.Replays()))
			}
			next := textMessage("again")
			if err := r.Append(Entry{Kind: KindMessage, Message: &next}); err != nil {
				t.Fatal(err)
			}
			if r.Aborted() {
				t.Fatal("a new message left Aborted set")
			}
		})
	}
}

func TestAbortedReplyAnswersPendingCallsAsUnknown(t *testing.T) {
	l := interruptedLog(t, []string{"read"}, func(l *Log) {
		intent(t, l, "c0", true)
		if err := l.MarkStopped(StopAborted); err != nil {
			t.Fatal(err)
		}
	})
	r := reopen(t, l)
	if r.Interrupted() || len(r.Replays()) != 0 {
		t.Fatalf("aborted log: interrupted %v, replays %q; want neither", r.Interrupted(), callIDs(r.Replays()))
	}
	if got := toolTexts(r.Messages()); !reflect.DeepEqual(got, []string{"c0:" + UnknownOutcomeText}) {
		t.Fatalf("aborted log results %q", got)
	}
}

func TestMarkStoppedSkipsAFinishedReply(t *testing.T) {
	l := Create(t.TempDir(), t.TempDir(), "")
	if err := l.MarkStopped(StopAborted); err != nil || l.Saved() {
		t.Fatalf("MarkStopped on an empty log: %v, saved %v; want nothing written", err, l.Saved())
	}
	user, reply := textMessage("hi"), core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockText, Text: "hello"}}}
	for _, m := range []*core.Message{&user, &reply} {
		if err := l.Append(Entry{Kind: KindMessage, Message: m}); err != nil {
			t.Fatal(err)
		}
	}
	end := l.End()
	if err := l.MarkStopped(StopAborted); err != nil || l.End() != end || l.Aborted() {
		t.Fatalf("MarkStopped after a final reply: %v, grew %d bytes, aborted %v", err, l.End()-end, l.Aborted())
	}
}

func TestAppendDurableSyncsAndReportsSyncFailure(t *testing.T) {
	l := interruptedLog(t, nil, func(*Log) {})
	syncs := 0
	r, err := openWithSync(l.Path(), func(*os.File) error { syncs++; return nil })
	if err != nil {
		t.Fatal(err)
	}
	before := syncs
	intent(t, r, "c0", true)
	if syncs == before {
		t.Fatal("AppendDurable did not sync the file")
	}
	boom := errors.New("sync failed")
	r, err = openWithSync(l.Path(), func(*os.File) error { return boom })
	if err != nil {
		t.Fatal(err)
	}
	if err := r.AppendDurable(Entry{Kind: KindToolIntent, CallID: "c0"}); !errors.Is(err, boom) {
		t.Fatalf("AppendDurable = %v, want the sync error", err)
	}
	if err := r.Append(Entry{Kind: KindStop, Text: StopAborted}); !errors.Is(err, boom) {
		t.Fatalf("an append after a failed sync = %v, want the sticky error", err)
	}
}

func TestAbortDuringResumedRunClearsInterrupted(t *testing.T) {
	l := interruptedLog(t, []string{"read"}, func(l *Log) { intent(t, l, "c0", true) })
	r := reopen(t, l)
	intent(t, r, "c0", true)
	if err := r.MarkStopped(StopAborted); err != nil {
		t.Fatal(err)
	}
	if r.Interrupted() || !r.Aborted() || len(r.Replays()) != 0 {
		t.Fatalf("live: interrupted %v, aborted %v, replays %q; want aborted only", r.Interrupted(), r.Aborted(), callIDs(r.Replays()))
	}
}

func TestReplaysInOneProcessHonorSavedPolicyAndAttempts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		intents []bool // saved in the resumed process, after the first attempt
	}{
		{"attempts exhausted", []bool{true, true}},
		{"last saved unsafe", []bool{false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := interruptedLog(t, []string{"read"}, func(l *Log) { intent(t, l, "c0", true) })
			r := reopen(t, l)
			for _, safe := range tc.intents {
				intent(t, r, "c0", safe) // a replay starts and saves no result
			}
			if got := r.Replays(); len(got) != 0 {
				t.Fatalf("Replays = %q, want none", callIDs(got))
			}
			if got := toolTexts(r.Messages()); !reflect.DeepEqual(got, []string{"c0:" + UnknownOutcomeText}) {
				t.Fatalf("results %q, want c0 answered as unknown", got)
			}
		})
	}
}

func TestNewReplyAfterResumeIsNotReplayed(t *testing.T) {
	l := interruptedLog(t, []string{"read"}, func(l *Log) { intent(t, l, "c0", true) })
	r := reopen(t, l)
	result(t, r, "c0", "zero")
	reply := core.Message{Role: core.RoleAssistant, Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "n0", Name: "read"}}}
	if err := r.Append(Entry{Kind: KindMessage, Message: &reply}); err != nil {
		t.Fatal(err)
	}
	intent(t, r, "n0", true)
	if r.Interrupted() || len(r.Replays()) != 0 {
		t.Fatalf("interrupted %v, replays %q; want a live turn", r.Interrupted(), callIDs(r.Replays()))
	}
}
