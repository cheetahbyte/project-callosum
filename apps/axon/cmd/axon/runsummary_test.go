package main

import (
	"strings"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/cheetahbyte/axon/internal/core"
)

func TestFormatDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, "0.0s"},
		{850 * time.Millisecond, "0.8s"},
		{4200 * time.Millisecond, "4.2s"},
		{9990 * time.Millisecond, "9.9s"},
		{12 * time.Second, "12s"},
		{59*time.Second + 900*time.Millisecond, "59s"},
		{83 * time.Second, "1m 23s"},
		{60 * time.Second, "1m 00s"},
		{59*time.Minute + 59*time.Second, "59m 59s"},
		{62 * time.Minute, "1h 02m"},
		{10*time.Hour + 5*time.Minute + 40*time.Second, "10h 05m"},
	}
	for _, c := range cases {
		if got := formatDuration(c.d); got != c.want {
			t.Errorf("formatDuration(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestSlowToolSuffix(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{0, ""},
		{1999 * time.Millisecond, ""},
		{2 * time.Second, "(2.0s)"},
		{34 * time.Second, "(34s)"},
		{95 * time.Second, "(1m 35s)"},
	}
	for _, c := range cases {
		if got := slowToolSuffix(c.d); got != c.want {
			t.Errorf("slowToolSuffix(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestUsageDelta(t *testing.T) {
	before := core.Usage{Input: 100, Output: 10, CacheRead: 50, CacheWrite: 5, Reasoning: 2, Cost: 0.01}
	after := core.Usage{Input: 400, Output: 70, CacheRead: 250, CacheWrite: 5, Reasoning: 12, Cost: 0.05}
	got := usageDelta(before, after)
	want := core.Usage{Input: 300, Output: 60, CacheRead: 200, CacheWrite: 0, Reasoning: 10}
	if got.Input != want.Input || got.Output != want.Output || got.CacheRead != want.CacheRead || got.CacheWrite != want.CacheWrite || got.Reasoning != want.Reasoning {
		t.Errorf("usageDelta = %+v, want %+v", got, want)
	}
	if d := got.Cost - 0.04; d > 1e-9 || d < -1e-9 {
		t.Errorf("cost delta = %v, want 0.04", got.Cost)
	}
	if usageDelta(after, after) != (core.Usage{}) {
		t.Error("an unchanged total must give a zero delta")
	}
}

func summaryLine(r runStats, width int) string {
	m, text := runSummary(r, width)
	return m + " " + text
}

func TestRunSummaryOutcomes(t *testing.T) {
	base := runStats{
		Elapsed: 83 * time.Second,
		Usage:   core.Usage{Input: 6000, CacheRead: 42000, CacheWrite: 200, Output: 2100, Cost: 0.0421},
		Tools:   14,
	}
	cases := []struct {
		name    string
		mutate  func(*runStats)
		want    string
		marker  string
		wantNot string
	}{
		{"done", func(_ *runStats) {}, "✓ 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out · $0.042", "✓", ""},
		{"interrupted", func(r *runStats) { r.Outcome = OutcomeInterrupted }, "■ interrupted · 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out · $0.042", "■", ""},
		{"failed", func(r *runStats) { r.Outcome = OutcomeFailed }, "✗ failed · 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out · $0.042", "✗", ""},
		{"no prices", func(r *runStats) { r.Usage.Cost = 0 }, "✓ 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out", "✓", "$"},
		{"zero tools", func(r *runStats) { r.Tools = 0 }, "✓ 1m 23s · 48.2k in (87% cached) · 2.1k out · $0.042", "✓", "tools"},
		{"one tool", func(r *runStats) { r.Tools = 1 }, "✓ 1m 23s · 1 tool · 48.2k in (87% cached) · 2.1k out · $0.042", "✓", ""},
		{"reasoning", func(r *runStats) { r.Usage.Reasoning = 1400 }, "✓ 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out (1.4k reasoning) · $0.042", "✓", ""},
		{"subagents", func(r *runStats) { r.Subagents = 2 }, "✓ 1m 23s · 14 tools · 2 subagents · 48.2k in (87% cached) · 2.1k out · $0.042", "✓", ""},
		{"one subagent only", func(r *runStats) { r.Subagents, r.Tools = 1, 0 }, "✓ 1m 23s · 1 subagent · 48.2k in (87% cached) · 2.1k out · $0.042", "✓", ""},
		{"requests", func(r *runStats) { r.Requests = 6 }, "✓ 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out · $0.042 · 6 requests", "✓", ""},
		{"one request", func(r *runStats) { r.Requests = 1 }, "✓ 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out · $0.042", "✓", "request"},
		{"dollars", func(r *runStats) { r.Usage.Cost = 12.345 }, "✓ 1m 23s · 14 tools · 48.2k in (87% cached) · 2.1k out · $12.35", "✓", ""},
		{"no tokens", func(r *runStats) { r.Usage = core.Usage{} }, "✓ 1m 23s · 14 tools", "✓", "in"},
		{"no input", func(r *runStats) { r.Usage = core.Usage{Output: 5} }, "✓ 1m 23s · 14 tools · 0 in · 5 out", "✓", "cached"},
	}
	for _, c := range cases {
		r := base
		c.mutate(&r)
		m, text := runSummary(r, 500)
		if line := m + " " + text; line != c.want {
			t.Errorf("%s: %q, want %q", c.name, line, c.want)
		}
		if m != c.marker {
			t.Errorf("%s: marker %q, want %q", c.name, m, c.marker)
		}
		if c.wantNot != "" && strings.Contains(text, c.wantNot) {
			t.Errorf("%s: %q contains %q", c.name, text, c.wantNot)
		}
	}
}

func TestRunSummaryDropsPartsInOrder(t *testing.T) {
	r := runStats{
		Elapsed:   83 * time.Second,
		Usage:     core.Usage{Input: 6000, CacheRead: 42000, CacheWrite: 200, Output: 2100, Reasoning: 1400, Cost: 0.0421},
		Tools:     14,
		Subagents: 2,
		Requests:  6,
	}
	steps := []string{
		"✓ 1m 23s · 14 tools · 2 subagents · 48.2k in (87% cached) · 2.1k out (1.4k reasoning) · $0.042 · 6 requests",
		"✓ 1m 23s · 14 tools · 2 subagents · 48.2k in (87% cached) · 2.1k out (1.4k reasoning) · $0.042",
		"✓ 1m 23s · 14 tools · 2 subagents · 48.2k in (87% cached) · 2.1k out · $0.042",
		"✓ 1m 23s · 14 tools · 2 subagents · 48.2k in · 2.1k out · $0.042",
		"✓ 1m 23s · 48.2k in · 2.1k out · $0.042",
		"✓ 1m 23s · 48.2k in · 2.1k out",
		"✓ 1m 23s · 48.2k in",
		"✓ 1m 23s",
	}
	for _, want := range steps {
		w := uniseg.StringWidth(want)
		if got := summaryLine(r, w); got != want {
			t.Errorf("width %d: %q, want %q", w, got, want)
		}
		if got := summaryLine(r, w+3); got != want && uniseg.StringWidth(got) > w+3 {
			t.Errorf("width %d: %q is wider", w+3, got)
		}
	}
}

func TestRunSummaryCountsRepeatedEditsAsOneFile(t *testing.T) {
	now := time.Time{}
	track := newRunTrack(now, core.Usage{})
	track.observe(core.Event{Kind: core.EvToolEnd, Change: &core.FileChange{Path: "/a", Added: 4, Removed: 1}})
	track.observe(core.Event{Kind: core.EvToolEnd, Parent: "script", Change: &core.FileChange{Path: "/a", Added: 2, Removed: 2}})
	track.observe(core.Event{Kind: core.EvToolEnd, Change: &core.FileChange{Path: "/empty"}})
	line := summaryLine(track.stats(now, core.Usage{}, OutcomeDone), 80)
	if !strings.Contains(line, "2 files edited · +6 −3") {
		t.Errorf("unexpected change summary: %q", line)
	}
}

func TestRunSummaryOmitsPartialLineTotals(t *testing.T) {
	now := time.Time{}
	track := newRunTrack(now, core.Usage{})
	track.observe(core.Event{Kind: core.EvToolEnd, Change: &core.FileChange{Path: "/a", Added: 4}})
	track.observe(core.Event{Kind: core.EvToolEnd, Change: &core.FileChange{Path: "/b", Added: 50, Removed: 45, LineCountsUnknown: true}})
	line := summaryLine(track.stats(now, core.Usage{}, OutcomeDone), 80)
	if !strings.HasSuffix(line, "2 files edited") {
		t.Errorf("expected only the verified file count: %q", line)
	}
}

func TestRunSummaryOmitsUnreportedChanges(t *testing.T) {
	now := time.Time{}
	track := newRunTrack(now, core.Usage{})
	call := &core.Block{Name: "bash"}
	track.observe(core.Event{Kind: core.EvToolStart, Call: call})
	track.observe(core.Event{Kind: core.EvToolEnd, Call: call})
	if line := summaryLine(track.stats(now, core.Usage{}, OutcomeDone), 80); strings.Contains(line, "edited") {
		t.Errorf("claimed edits without a reported file change: %q", line)
	}
}

func TestRunSummaryDropsLineCountsBeforeFileCount(t *testing.T) {
	r := runStats{Changes: runChanges{files: 1, added: 84, removed: 21}}
	const want = "✓ 0.0s · 1 file edited"
	if got := summaryLine(r, uniseg.StringWidth(want)); got != want {
		t.Errorf("narrow summary = %q, want %q", got, want)
	}
}

func TestRunSummaryNeverWiderThanWidth(t *testing.T) {
	r := runStats{
		Elapsed: 3725 * time.Second, Outcome: OutcomeInterrupted,
		Usage: core.Usage{Input: 6000, CacheRead: 42000, Output: 2100, Reasoning: 1400, Cost: 3.2},
		Tools: 140, Subagents: 12, Requests: 60,
		Changes: runChanges{files: 3, added: 84, removed: 21},
	}
	for w := 1; w < 140; w++ {
		m, text := runSummary(r, w)
		if got := uniseg.StringWidth(m + " " + text); got > w {
			t.Errorf("width %d: %q is %d wide", w, m+" "+text, got)
		}
	}
}

func quietLine(r runStats) string {
	m, text := quietSummary(r, 80)
	return strings.TrimSpace(m + " " + text)
}

func TestQuietSummaryShowsCheckLinesAndTime(t *testing.T) {
	r := runStats{Elapsed: 8400 * time.Millisecond, Check: checkPassed, Changes: runChanges{files: 1, added: 1, removed: 1}}
	if got, want := quietLine(r), "✓ Check passed · +1 −1 · 8.4s"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestQuietSummaryLeavesOutTheTimeAlone(t *testing.T) {
	r := runStats{Elapsed: 3 * time.Second, Tools: 6, Reads: 4, Requests: 3}
	if got := quietLine(r); got != "" {
		t.Errorf("a run with nothing but its time shows %q", got)
	}
}

func TestQuietSummaryLeavesOutUnknownLineCounts(t *testing.T) {
	r := runStats{Elapsed: time.Second, Changes: runChanges{files: 2, added: 5, linesUnknown: true}}
	if got, want := quietLine(r), "✓ 2 files edited · 1.0s"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestQuietSummaryKeepsAnInterruption(t *testing.T) {
	r := runStats{Elapsed: 2 * time.Second, Outcome: OutcomeInterrupted}
	if got, want := quietLine(r), "■ interrupted · 2.0s"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestQuietSummaryMarksAFailedCheck(t *testing.T) {
	r := runStats{Elapsed: time.Second, Check: checkFailed}
	if got, want := quietLine(r), "✗ Check failed · 1.0s"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRunTrackKeepsTheLastCheck(t *testing.T) {
	track := newRunTrack(time.Time{}, core.Usage{})
	track.observe(core.Event{Kind: core.EvCheckEnd, Check: &core.CheckResult{Command: "make test"}})
	track.observe(core.Event{Kind: core.EvCheckEnd, Check: &core.CheckResult{Command: "make test", Passed: true}})
	track.observe(core.Event{Kind: core.EvCheckEnd, Check: &core.CheckResult{Passed: false, OpenSteps: []string{"step"}}})
	if got := track.stats(time.Time{}, core.Usage{}, OutcomeDone).Check; got != checkPassed {
		t.Errorf("check %v, want passed: the plan step gate is no test run", got)
	}
}
