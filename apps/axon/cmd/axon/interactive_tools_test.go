package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

// views draws lines in a transcript and returns its rows in the quiet and
// in the detailed view, without styles.
func views(lines []string) (quiet, detail []string) {
	tr := tui.NewTranscript(100, 1<<20)
	tr.Append(lines...)
	q, _ := tr.View(80, 50)
	tr.SetDetail(true)
	d, _ := tr.View(80, 50)
	return unstyled(q), unstyled(d)
}

func unstyled(rows []string) []string {
	out := plain(rows)
	for i, r := range out {
		out[i] = osc.ReplaceAllString(r, "")
	}
	return out
}

var osc = regexp.MustCompile(`\x1b\][^\x1b]*\x1b\\`)

func call(name, args string, failed bool) groupCall {
	state, rows := callOK, []string(nil)
	if failed {
		state, rows = callFailed, []string{"  └ error"}
	}
	header := quietToolHeader(state, name, mainArgument(name, json.RawMessage(args)), 80, "")
	return groupCall{name: name, key: retryKey(name, json.RawMessage(args)), failed: failed, rows: append([]string{header}, rows...)}
}

// grouped takes a group of calls that spanned span, after a blank line.
func grouped(span time.Duration, calls ...groupCall) []string {
	var g toolGroup
	t0 := time.Unix(1000, 0)
	for _, c := range calls {
		g.add(c, t0, t0.Add(span))
	}
	return g.take(80, true)
}

func passRecord() *core.RunRecord {
	return &core.RunRecord{Check: core.RecordCheck{Result: "passed"}, Steps: []core.RecordStep{{State: "verified"}, {State: "present"}}}
}
func otherRecord() *core.RunRecord {
	return &core.RunRecord{Check: core.RecordCheck{Result: "failed"}, Changed: []string{"a", "b", "c"}, Steps: []core.RecordStep{{State: "verified", Text: "Run `go vet ./...`. Expected: passes"}, {State: "stale", Text: "Run `go test ./...`. Expected: passes"}, {State: "no matching command", Text: "Run `bun test`. Expected: passes", Hint: "cd web && bun test"}}}
}
func TestRunRecordRowsPassForm(t *testing.T) {
	for _, tc := range []struct {
		r      *core.RunRecord
		header string
	}{{passRecord(), "▸ Run record · check passed · 2 steps with evidence"}, {&core.RunRecord{Check: core.RecordCheck{Result: "passed"}}, "▸ Run record · check passed"}, {&core.RunRecord{Check: core.RecordCheck{Result: "none"}, Steps: []core.RecordStep{{State: "verified"}}}, "▸ Run record · no project check found · 1 step with evidence"}} {
		q, d := views(append([]string{"answer"}, runRecordLines(tc.r, 80, false)...))
		want := []string{"answer", "", tc.header}
		if !slices.Equal(q, want) || !slices.Equal(d, want) {
			t.Fatalf("quiet %q detail %q", q, d)
		}
	}
}
func TestRunRecordRowsOtherForm(t *testing.T) {
	q, d := views(append([]string{"answer"}, runRecordLines(otherRecord(), 80, false)...))
	want := []string{"answer", "", "▸ Run record", "  └  Check failed · 3 files changed", "     Evidence: 1 satisfied · 1 stale · 1 unverified", "     stale · Run `go test ./...`. Expected: passes", "     no matching command · Run `bun test`. Expected: passes", "       hint: cd web && bun test"}
	if !slices.Equal(q, want) || !slices.Equal(d, want) {
		t.Fatalf("quiet %q detail %q", q, d)
	}
}
func TestRunRecordSeparatesMissingCheckFromEvidence(t *testing.T) {
	r := &core.RunRecord{Check: core.RecordCheck{Result: "none"}, Changed: []string{"a"}, Steps: []core.RecordStep{
		{State: "failed", Text: "Run `go test ./...`", Command: &core.RecordCommand{Text: "go test ./...", Dir: "/repo/sub", Outcome: &core.Outcome{Kind: core.OutcomeExit, Code: 1}}},
		{State: "stale", Text: "Capture `docs/evidence/a.txt`"},
		{State: "missing", Text: "Capture `docs/evidence/b.txt`", Reason: "outside docs/evidence"},
		{State: "still running", Text: "Run `make`", Command: &core.RecordCommand{Text: "make", Dir: "/repo"}},
	}}
	q, d := views(runRecordLines(r, 80, true))
	want := []string{"▸ Run record", "  └  No project check found · 1 file changed", "     Evidence: 1 failed · 1 stale · 2 unverified",
		"     failed · Run `go test ./...`", "       ran: go test ./... · in /repo/sub · exit 1",
		"     stale · Capture `docs/evidence/a.txt`",
		"     missing · Capture `docs/evidence/b.txt`", "       reason: outside docs/evidence",
		"     still running · Run `make`", "       ran: make · in /repo · not ended"}
	if !slices.Equal(q, want) || !slices.Equal(d, want) {
		t.Fatalf("quiet %q detail %q", q, d)
	}
}
func TestRunRecordNeverHidesUnknownSteps(t *testing.T) {
	r := passRecord()
	r.Check = core.RecordCheck{Command: "./check.sh", Result: "passed", FailedAttempts: 1}
	r.StepsOmitted, r.Incomplete, r.OpenSteps = 3, true, []string{"Task 2 · step 4"}
	q, d := views(runRecordLines(r, 80, true))
	want := []string{"▸ Run record", "  └  Check passed · 1 failed attempt · 0 files changed", "     Evidence: 2 satisfied · 3 not shown · observations incomplete",
		"     3 more steps not shown; their evidence is unknown here", "     open · Task 2 · step 4"}
	if !slices.Equal(q, want) || !slices.Equal(d, want) {
		t.Fatalf("quiet %q detail %q", q, d)
	}
}
func TestRunRecordEventReachesTranscript(t *testing.T) {
	a := &attachUI{screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80}
	a.event(core.Event{Kind: core.EvRunRecord, Record: passRecord()})
	rows, _ := a.screen.Transcript().View(80, 50)
	if !slices.Contains(unstyled(rows), "▸ Run record · check passed · 2 steps with evidence") {
		t.Fatalf("rows %q", unstyled(rows))
	}
}
func TestRunRecordCapture(t *testing.T) {
	path := os.Getenv("AXON_EVIDENCE")
	if path == "" {
		t.Skip("AXON_EVIDENCE not set")
	}
	var b strings.Builder
	for _, tc := range []struct {
		name string
		r    *core.RunRecord
	}{{"other", otherRecord()}, {"pass", passRecord()}} {
		q, d := views(runRecordLines(tc.r, 80, false))
		for _, v := range []struct {
			name string
			rows []string
		}{{"quiet", q}, {"detailed", d}} {
			fmt.Fprintf(&b, "%s %s\n%s\n", v.name, tc.name, strings.Join(v.rows, "\n"))
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestQuietActivitySpansAssistantTurnsWithThinking(t *testing.T) {
	a := &attachUI{screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80, showThinking: true, lastBlank: true}
	for i, command := range []string{"ls", "pwd"} {
		if i != 0 {
			a.event(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaThinking, Text: "Reviewing output\nChoosing next step"}})
			q, d := views(a.liveTools())
			if len(q) != 1 || !strings.HasPrefix(q[0], "▸ 1 command") {
				t.Errorf("quiet live transcript %q", q)
			}
			if want := []string{"▸ Bash(ls) · 1 line", "", "✻ Reviewing output", "  Choosing next step"}; !slices.Equal(d, want) {
				t.Errorf("detailed live transcript %q, want %q", d, want)
			}
			a.event(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "\n"}})
		}
		a.event(core.Event{Kind: core.EvAssistant})
		a.event(toolEvent(core.EvToolEnd, command, "bash", fmt.Sprintf(`{"command":%q}`, command), "", false))
	}
	a.event(core.Event{Kind: core.EvDelta, Delta: core.Delta{Kind: core.DeltaText, Text: "Done."}})
	a.event(core.Event{Kind: core.EvAssistant})
	tr := a.screen.Transcript()
	q, _ := tr.View(80, 50)
	quiet := unstyled(q)
	if len(quiet) != 3 || !strings.HasPrefix(quiet[0], "▸ 2 commands") || quiet[1] != "" || quiet[2] != "⏺ Done." {
		t.Errorf("quiet transcript %q", quiet)
	}
	tr.SetDetail(true)
	d, _ := tr.View(80, 50)
	detail := strings.Join(unstyled(d), "\n")
	if want := "▸ Bash(ls) · 1 line\n\n✻ Reviewing output\n  Choosing next step\n\n▸ Bash(pwd)"; !strings.Contains(detail, want) {
		t.Errorf("detail transcript %q, want %q", detail, want)
	}
}

func TestQuietViewCountsCallsInOneActivityRow(t *testing.T) {
	quiet, _ := views(grouped(3100*time.Millisecond,
		call("grep", `{"query":"a"}`, false), call("read", `{"path":"a.go"}`, false),
		call("read", `{"path":"b.go"}`, false), call("find", `{"query":"c"}`, false),
		call("read", `{"path":"c.go"}`, false), call("read", `{"path":"d.go"}`, false)))
	if want := []string{"▸ 4 reads · 2 searches · 3.1s"}; !slices.Equal(quiet, want) {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
}

func TestDetailedViewShowsEachCallInOrder(t *testing.T) {
	_, detail := views(grouped(time.Second, call("read", `{"path":"a.go"}`, false), call("bash", `{"command":"ls"}`, false)))
	if want := []string{"▸ Read(a.go)", "", "▸ Bash(ls)"}; !slices.Equal(detail, want) {
		t.Errorf("detailed view %q, want %q", detail, want)
	}
}

func TestActivityRowLeavesOutAnUnknownTime(t *testing.T) {
	quiet, _ := views(grouped(0, call("bash", `{"command":"ls"}`, false), call("mystery", `{}`, false)))
	if want := []string{"▸ 1 command · 1 tool call"}; !slices.Equal(quiet, want) {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
}

func TestFailureRetriedSuccessfullyIsHiddenInTheQuietView(t *testing.T) {
	quiet, detail := views(grouped(time.Second, call("bash", `{"command":"go test ./..."}`, true), call("bash", `{"command": "go test ./..."}`, false)))
	if want := []string{"▸ 2 commands · 1.0s"}; !slices.Equal(quiet, want) {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
	if want := []string{"▸ Bash(go test ./...)", "  └ error", "", "▸ Bash(go test ./...)"}; !slices.Equal(detail, want) {
		t.Errorf("detailed view %q, want %q", detail, want)
	}
}

func TestFailureFollowedByADifferentCallStaysInTheQuietView(t *testing.T) {
	quiet, _ := views(grouped(time.Second, call("bash", `{"command":"go test ./..."}`, true), call("bash", `{"command":"go vet ./..."}`, false)))
	if want := []string{"▸ Bash(go test ./...)", "  └ error", "", "▸ 1 command · 1.0s"}; !slices.Equal(quiet, want) {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
}

func TestSuccessBeforeAFailureDoesNotResolveIt(t *testing.T) {
	quiet, _ := views(grouped(time.Second, call("read", `{"path":"a.go"}`, false), call("read", `{"path":"a.go"}`, true)))
	if want := []string{"▸ Read(a.go)", "  └ error", "", "▸ 1 read · 1.0s"}; !slices.Equal(quiet, want) {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
}

func TestEditRetryResolvesByFileNotReplacement(t *testing.T) {
	failed := retryKey("edit", json.RawMessage(`{"path":"a.go","edits":[{"oldText":"x","newText":"y"}]}`))
	retried := retryKey("edit", json.RawMessage(`{"path":"a.go","edits":[{"oldText":"x ","newText":"y"}]}`))
	if failed != retried || failed == "" {
		t.Errorf("keys %q and %q, want the same file", failed, retried)
	}
}

func TestCallWithoutArgumentsResolvesNothing(t *testing.T) {
	quiet, _ := views(grouped(0, call("task_stop", `{}`, true), call("task_stop", `{}`, false)))
	if len(quiet) != 4 || quiet[1] != "  └ error" {
		t.Errorf("quiet view %q, want the failure kept", quiet)
	}
}

func TestPassedCheckShowsOnlyInTheDetailedView(t *testing.T) {
	r := &core.CheckResult{Command: "./scripts/check.sh", Passed: true, Elapsed: time.Second}
	quiet, detail := views(append([]string{"answer"}, checkLines(r, 80, false)...))
	if want := []string{"answer"}; !slices.Equal(quiet, want) {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
	if len(detail) != 3 || detail[1] != "" {
		t.Errorf("detailed view %q, want the answer, a blank, and the check", detail)
	}
}

func TestFailedRetryResolvesNothing(t *testing.T) {
	quiet, _ := views(grouped(0, call("bash", `{"command":"make"}`, true), call("bash", `{"command":"make"}`, true)))
	if want := []string{"▸ Bash(make)", "  └ error", "", "▸ Bash(make)", "  └ error"}; !slices.Equal(quiet, want) {
		t.Errorf("quiet view %q, want %q", quiet, want)
	}
}
