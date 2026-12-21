package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// assistantRun runs `callosum assistant ARGS` in this process.
func assistantRun(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, diag bytes.Buffer
	code = run(append([]string{"assistant"}, args...), &out, &diag)
	return out.String(), diag.String(), code
}

func assistantOK(t *testing.T, args ...string) string {
	t.Helper()
	out, diag, code := assistantRun(t, args...)
	if code != 0 {
		t.Fatalf("assistant %q: status %d, stdout %q, stderr %q", args, code, out, diag)
	}
	return out
}

func lines(s string) []string { return strings.Split(strings.TrimSuffix(s, "\n"), "\n") }

func TestAssistantCommandTriggersARunAndShowsItsOutcome(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	gateway.setenv(t)

	id := field(t, assistantOK(t, "create", "ada"), "assistant=")
	resp := field(t, assistantOK(t, "assign", "ada", "keep the tests green"), "responsibility=")
	general := field(t, assistantOK(t, "remember", "ada", "prefers small commits"), "memory=")
	scoped := assistantOK(t, "remember", "--responsibility", resp, "ada", "the flaky one is TestClock")
	wantParts(t, scoped, "scope=responsibility:"+resp)
	wantParts(t, assistantOK(t, "forget", general), "memory="+general, "scope=assistant", "forgotten=")

	out, diag, code := assistantRun(t, "trigger", "--trigger-id", "t1", "--timeout", "30s", resp)
	if code != 0 || out != "done" {
		t.Fatalf("trigger: status %d, stdout %q, stderr %q", code, out, diag)
	}
	runID := field(t, lineFor(t, lines(diag), "conversation=", ""), " run=")
	wantParts(t, lineFor(t, lines(diag), "trigger=t1", ""), "responsibility="+resp, "run="+runID, "outcome=completed")
	reqs := gateway.requests()
	if len(reqs) != 1 || !strings.Contains(lastText(reqs[0]), "keep the tests green") || !strings.Contains(lastText(reqs[0]), "TestClock") ||
		strings.Contains(lastText(reqs[0]), "prefers small commits") {
		t.Fatalf("requests = %d, prompt %q", len(reqs), lastText(reqs[0]))
	}

	status := lines(assistantOK(t, "status", "ada"))
	wantParts(t, lineFor(t, status, "assistant "+id, ""), `name="ada"`)
	wantParts(t, lineFor(t, status, "responsibility "+resp, ""), "state=active", `objective="keep the tests green"`)
	wantParts(t, lineFor(t, status, "memory "+general, ""), "scope=assistant", "forgotten=")
	if strings.Contains(strings.Join(status, "\n"), "prefers small commits") {
		t.Error("status shows forgotten text")
	}
	wantParts(t, lineFor(t, status, "memory ", "TestClock"), "scope=responsibility:"+resp)
	wantParts(t, lineFor(t, status, "work t1", ""), "run="+runID, "outcome=completed", "live=false")

	// The linked run is ordinary saved work.
	var hist, hdiag bytes.Buffer
	if code := run([]string{"history", runID}, &hist, &hdiag); code != 0 || !strings.Contains(hist.String(), "outcome completed") {
		t.Fatalf("history %s: status %d, %q %q", runID, code, hist.String(), hdiag.String())
	}
}

func lastText(req wire.Request) string {
	var b strings.Builder
	for _, block := range lastMessage(req).Blocks {
		b.WriteString(block.Text)
	}
	return b.String()
}

func TestAssistantCommandRefusesTriggerAfterEnd(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done", "") })
	gateway.setenv(t)
	assistantOK(t, "create", "ada")
	resp := field(t, assistantOK(t, "assign", "ada", "water the plants"), "responsibility=")
	assistantOK(t, "trigger", "--trigger-id", "t1", resp)

	wantParts(t, assistantOK(t, "end", resp), "responsibility="+resp, "state=ended")
	out, diag, code := assistantRun(t, "trigger", "--trigger-id", "t2", resp)
	if code != 1 || out != "" || !strings.Contains(diag, "has ended") || !strings.Contains(diag, "nothing was recorded or sent") {
		t.Fatalf("trigger after end: status %d, stdout %q, stderr %q", code, out, diag)
	}
	if n := len(gateway.requests()); n != 1 {
		t.Errorf("requests = %d, want only the one before the end", n)
	}
	status := lines(assistantOK(t, "status", "ada"))
	wantParts(t, lineFor(t, status, "responsibility "+resp, ""), "state=ended")
	lineFor(t, status, "work t1", "outcome=completed")
	for _, l := range status {
		if strings.HasPrefix(l, "work t2") {
			t.Errorf("refused trigger was recorded: %q", l)
		}
	}
	if _, diag, code := assistantRun(t, "end", resp); code != 1 || !strings.Contains(diag, "has ended") {
		t.Errorf("ending again: status %d, stderr %q", code, diag)
	}
}

func TestAssistantScheduleShowsWindowAndStreamsAttributedRun(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	gateway := newScripted(t, func(int, wire.Request) string { return answer("checked in", "") })
	gateway.setenv(t)
	assistantOK(t, "create", "ada")
	resp := field(t, assistantOK(t, "assign", "ada", "review the build"), "responsibility=")

	due := time.Now().UTC().Add(2 * time.Second)
	out, diag, code := assistantRun(t, "schedule", "--trigger-id", "build-check", "--at", due.Format(time.RFC3339Nano),
		"--start-within", "30s", "--timeout", "5m", resp)
	if code != 0 || out != "checked in" {
		t.Fatalf("schedule: status %d, stdout %q, stderr %q", code, out, diag)
	}
	shown := lines(diag)
	if len(shown) == 0 {
		t.Fatal("missing schedule progress")
	}
	wantParts(t, shown[0], "state=waiting", "due="+due.Format(time.RFC3339Nano), "deadline="+due.Add(30*time.Second).Format(time.RFC3339Nano))
	work := lineFor(t, shown, "trigger=build-check", "outcome=completed")
	runID := field(t, work, " run=")
	conversationID := field(t, work, " conversation=")
	status := lines(assistantOK(t, "status", "ada"))
	wantParts(t, lineFor(t, status, "work build-check", ""), "responsibility="+resp,
		"run="+runID, "conversation="+conversationID, "outcome=completed")
	if reqs := gateway.requests(); len(reqs) != 1 || !strings.Contains(lastText(reqs[0]), "review the build") {
		t.Fatalf("requests = %+v, want one check-in on the build", reqs)
	}
}

func TestAssistantCommandUsage(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("CALLOSUM_HOME", t.TempDir())
	for _, args := range [][]string{
		{},
		{"frobnicate", "x"},
		{"create"},
		{"create", " "},
		{"trigger", "--responsibility", "r", "x"},
		{"remember", "--trigger-id", "t", "ada", "text"},
		{"trigger", "--timeout", "0s", "x"},
		{"status", "a", "b"},
	} {
		out, diag, code := assistantRun(t, args...)
		if code != 2 || out != "" || !strings.Contains(diag, "Usage: callosum assistant") {
			t.Errorf("%q: status %d, stdout %q, stderr %q", args, code, out, diag)
		}
	}
	if out, _, code := assistantRun(t, "--help"); code != 0 || !strings.Contains(out, "Usage: callosum assistant") {
		t.Errorf("--help: status %d, stdout %q", code, out)
	}
	if _, diag, code := assistantRun(t, "status", "nobody"); code != 1 || !strings.Contains(diag, "no assistant") {
		t.Errorf("unknown assistant: status %d, stderr %q", code, diag)
	}
}
