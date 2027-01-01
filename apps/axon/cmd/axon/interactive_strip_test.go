package main

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/agentinfo"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestStripWorkersFollowVisibleOwners(t *testing.T) {
	now := time.Unix(1000, 0)
	infos := []agentinfo.Info{
		{ID: "worker", ParentID: "lead", Nick: "Worker", State: agentinfo.StateNeedsInput, Started: now},
		{ID: "other", Nick: "Other", State: agentinfo.StateWorking, Started: now},
		{ID: "lead", Nick: "Lead", State: agentinfo.StateWorking, Started: now},
		{ID: "orphan", ParentID: "missing", Nick: "Orphan", State: agentinfo.StateWorking, Started: now},
		{ID: "done", ParentID: "lead", Nick: "Done", State: agentinfo.StateCompleted, Started: now, Ended: now.Add(time.Second)},
	}
	rows := stripAgents(infos, now.Add(time.Minute), "", now)
	var names []string
	for _, row := range rows {
		names = append(names, row.Name)
	}
	if want := []string{"Other", "Lead", "Worker", "Done", "Orphan"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("order = %v, want %v", names, want)
	}
	for i, row := range rows {
		want := 0
		if i == 2 || i == 3 {
			want = 1
		}
		if row.Depth != want {
			t.Errorf("%s depth = %d, want %d", row.Name, row.Depth, want)
		}
	}
	if rows[2].State != tui.StripNeedsInput || rows[3].State != tui.StripDone {
		t.Fatalf("grouping lost status: %+v", rows)
	}
}

func TestStripAgents(t *testing.T) {
	t0 := time.Unix(1000, 0)
	infos := []agentinfo.Info{
		{ID: "0", Nick: "Old", State: agentinfo.StateCompleted, Started: t0.Add(-time.Hour), Ended: t0.Add(-time.Minute)},
		{ID: "1", Nick: "Bolt", Description: "Read docs", State: agentinfo.StateWorking, Activity: "x", ToolUses: 5, Started: t0, Usage: core.Usage{Input: 1000, Output: 200, CacheWrite: 300}},
		{ID: "2", Nick: "Fig", State: agentinfo.StateCompleted, ToolUses: 1, Started: t0.Add(time.Second), Ended: t0.Add(50 * time.Second), Usage: core.Usage{Input: 5000, Output: 1200}},
		{ID: "3", Name: "c", State: agentinfo.StateNeedsInput, Activity: "q?", Started: t0.Add(2 * time.Second)},
		{ID: "4", Nick: "Nori", State: agentinfo.StateFailed, Activity: "boom", Started: t0, Ended: t0.Add(3 * time.Second)},
	}
	agents := stripAgents(infos, t0.Add(72*time.Second), "", t0)
	want := []tui.StripAgent{
		{Name: "c", Activity: "asks: q?", Duration: "1m 10s", Tokens: "0 tokens", State: tui.StripNeedsInput},
		{Name: "Bolt", Task: "Read docs", Duration: "1m 12s", Tokens: "1.5k tokens", Glyph: agentGlyphs[1]},
		{Name: "Fig", Duration: "49s", Tokens: "6.2k tokens", State: tui.StripDone},
		{Name: "Nori", Activity: "failed: boom", Duration: "3s", Tokens: "0 tokens", State: tui.StripFailed},
	}
	if !reflect.DeepEqual(agents, want) {
		t.Errorf("strip = %+v\nwant    %+v", agents, want)
	}
	if a := stripAgents(infos, t0, "✶", t0); a[1].Glyph != "✶" {
		t.Errorf("a running session's icon is not used: %+v", a[1])
	}
	if a := stripAgents(infos[2:3], t0, "", t0); a != nil {
		t.Errorf("ended agents alone keep the strip: %+v", a)
	}
}

// stripNames lists each row as name/state/depth.
func stripNames(rows []tui.StripAgent) []string {
	var out []string
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s/%v/%d", r.Name, r.State, r.Depth))
	}
	return out
}

func TestStripHidesAgentsFinishedBeforeTheTurn(t *testing.T) {
	turn := time.Unix(10000, 0)
	infos := []agentinfo.Info{
		{ID: "lead", Nick: "Lead", State: agentinfo.StateWorking, Started: turn.Add(-time.Hour)},
		{ID: "olddone", ParentID: "lead", Nick: "OldDone", State: agentinfo.StateCompleted, Started: turn.Add(-50 * time.Minute), Ended: turn.Add(-10 * time.Minute)},
		{ID: "oldfail", ParentID: "lead", Nick: "OldFail", State: agentinfo.StateFailed, Started: turn.Add(-50 * time.Minute), Ended: turn.Add(-5 * time.Minute)},
		{ID: "newdone", ParentID: "lead", Nick: "NewDone", State: agentinfo.StateCompleted, Started: turn, Ended: turn.Add(5 * time.Second)},
		{ID: "newfail", ParentID: "lead", Nick: "NewFail", State: agentinfo.StateFailed, Started: turn, Ended: turn.Add(6 * time.Second)},
	}
	got := stripNames(stripAgents(infos, turn.Add(time.Minute), "", turn))
	want := []string{
		fmt.Sprintf("Lead/%v/0", tui.StripWorking),
		fmt.Sprintf("NewDone/%v/1", tui.StripDone),
		fmt.Sprintf("NewFail/%v/1", tui.StripFailed),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestStripKeepsAgentStartedEarlierThatFinishesThisTurn(t *testing.T) {
	turn := time.Unix(10000, 0)
	infos := []agentinfo.Info{
		{ID: "live", Nick: "Live", State: agentinfo.StateWorking, Started: turn.Add(-time.Hour)},
		{ID: "long", Nick: "Long", State: agentinfo.StateCompleted, Started: turn.Add(-30 * time.Minute), Ended: turn.Add(time.Second)},
		{ID: "edge", Nick: "Edge", State: agentinfo.StateFailed, Started: turn.Add(-time.Minute), Ended: turn},
	}
	got := stripNames(stripAgents(infos, turn.Add(time.Minute), "", turn))
	want := []string{
		fmt.Sprintf("Live/%v/0", tui.StripWorking),
		fmt.Sprintf("Long/%v/0", tui.StripDone),
		fmt.Sprintf("Edge/%v/0", tui.StripFailed),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestStripWithoutTurnShowsOnlyLiveAgents(t *testing.T) {
	t0 := time.Unix(10000, 0)
	infos := []agentinfo.Info{
		{ID: "done", Nick: "Done", State: agentinfo.StateCompleted, Started: t0, Ended: t0.Add(time.Second)},
		{ID: "live", Nick: "Live", State: agentinfo.StateNeedsInput, Started: t0},
	}
	got := stripNames(stripAgents(infos, t0.Add(time.Minute), "", time.Time{}))
	if want := []string{fmt.Sprintf("Live/%v/0", tui.StripNeedsInput)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestStripLiveWorkerOfHiddenOwnerIsTopLevel(t *testing.T) {
	turn := time.Unix(10000, 0)
	infos := []agentinfo.Info{
		{ID: "lead", Nick: "Lead", State: agentinfo.StateCompleted, Started: turn.Add(-time.Hour), Ended: turn.Add(-time.Minute)},
		{ID: "worker", ParentID: "lead", Nick: "Worker", State: agentinfo.StateWorking, Started: turn.Add(-30 * time.Minute)},
	}
	got := stripNames(stripAgents(infos, turn.Add(time.Minute), "", turn))
	if want := []string{fmt.Sprintf("Worker/%v/0", tui.StripWorking)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestStripExcludesWorkerUsageFromLead(t *testing.T) {
	now := time.Now()
	rows := stripAgents([]agentinfo.Info{
		{ID: "lead", CanDelegate: true, Model: "astra", State: agentinfo.StateWorking, Usage: core.Usage{Input: 900, Cost: 0.75}},
		{ID: "leaf", ParentID: "lead", State: agentinfo.StateWorking, Usage: core.Usage{Input: 400, Cost: 0.25}},
	}, now, "", now)
	if !rows[0].CanDelegate || rows[0].Model != "astra" || rows[0].Tokens != "500 tokens" || rows[1].CanDelegate || rows[1].Tokens != "400 tokens" {
		t.Fatalf("rows = %+v", rows)
	}
}
