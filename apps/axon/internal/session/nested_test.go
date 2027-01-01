package session

import (
	"fmt"
	"strings"
	"testing"
)

func nestedEntry(parent, id, name string, passed *bool) Entry {
	return Entry{Kind: KindToolNested, Source: parent, Path: parent + "." + id, Text: name, Passed: passed}
}

func TestNestedReportTellsEndedFromUnresolved(t *testing.T) {
	ok, failed := true, false
	var n nestedLedger
	for _, e := range []Entry{
		nestedEntry("p", "1", "read", &ok), // replay-safe: outcome only
		nestedEntry("p", "2", "write", nil),
		nestedEntry("p", "3", "bash", nil),
		nestedEntry("p", "2", "write", &ok),
		nestedEntry("p", "4", "edit", nil),
		nestedEntry("p", "4", "edit", &failed),
		nestedEntry("other", "1", "bash", nil),
	} {
		n.note(e)
	}
	got := n.report("p")
	for _, want := range []string{"\n- 1 read: ok\n", "\n- 2 write: ok\n", "\n- 3 bash: outcome unknown\n", "\n- 4 edit: error\n", "Do not rerun the whole call"} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "other") {
		t.Errorf("report names another parent's call:\n%s", got)
	}
	if n.report("none") != "" {
		t.Error("report for a call without nested calls is not empty")
	}
	n.reset()
	if n.report("p") != "" {
		t.Error("report after reset is not empty")
	}
}

func TestNestedReportIsBoundedButKeepsUnresolvedCalls(t *testing.T) {
	ok := true
	var n nestedLedger
	n.note(nestedEntry("p", "0", "bash", nil)) // still running at the crash
	for i := 1; i <= 3*maxNestedShown; i++ {
		id := fmt.Sprint(i)
		n.note(nestedEntry("p", id, "write", nil))
		n.note(nestedEntry("p", id, "write", &ok))
	}
	n.note(nestedEntry("p", "late", "write", nil)) // started after many ended
	// The ended calls shown, plus the two unresolved ones.
	if c := len(n.parents["p"].calls); c > maxNestedShown+2 {
		t.Fatalf("kept %d calls, want at most %d", c, maxNestedShown+2)
	}
	got := n.report("p")
	for _, want := range []string{"- 0 bash: outcome unknown", "- late write: outcome unknown", "more ended:"} {
		if !strings.Contains(got, want) {
			t.Errorf("report lacks %q:\n%s", want, got)
		}
	}
	shown := strings.Count(got, "write: ok")
	more := 0
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "more ended:") {
			_, _ = fmt.Sscanf(line, "- %d more ended", &more)
		}
	}
	if shown+more != 3*maxNestedShown {
		t.Fatalf("report accounts for %d+%d ended calls, want %d:\n%s", shown, more, 3*maxNestedShown, got)
	}
}

func TestReopenedLogReportsNestedCallsOfTheLastReplyOnly(t *testing.T) {
	ok := true
	l, _ := newLog(t)
	appendAll(t, l,
		userEntry("one"),
		assistantCalls("p"),
		nestedEntry("p", "1", "write", nil),
		nestedEntry("p", "1", "write", &ok),
		toolResult("p", "done"),
		userEntry("two"),
		assistantCalls("p", "q"), // a provider may reuse a call id
		nestedEntry("p", "1", "bash", nil),
		toolResult("q", "done"),
	)
	texts := func(l *Log) map[string]string {
		got := map[string]string{}
		for _, m := range l.Messages() {
			got[m.CallID] = m.Text() // the last result per call id
		}
		return got
	}

	// Interrupted: keepReplayable answers p.
	reopened, err := Open(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	got := texts(reopened)["p"]
	if !strings.HasPrefix(got, UnknownOutcomeText) || !strings.Contains(got, "\n- 1 bash: outcome unknown\n") {
		t.Fatalf("result of p lacks its nested call:\n%s", got)
	}
	if strings.Contains(got, "write") {
		t.Fatalf("result of p reports a nested call of an earlier reply:\n%s", got)
	}

	// Aborted: answerDangling answers p.
	appendAll(t, reopened, Entry{Kind: KindStop, Text: StopAborted})
	again, err := Open(l.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := texts(again)["p"]; !strings.Contains(got, "\n- 1 bash: outcome unknown\n") {
		t.Fatalf("result of p after an abort lacks its nested call:\n%s", got)
	}
}
