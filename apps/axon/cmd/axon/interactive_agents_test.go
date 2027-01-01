package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/agentinfo"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestAgentRowsOrderAndAges(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := t0.Add(10 * time.Minute)
	infos := []agentinfo.Info{
		{ID: "done-old", State: agentinfo.StateCompleted, Started: t0, Ended: t0.Add(time.Minute), Name: "n"},
		{ID: "work-late", State: agentinfo.StateWorking, Started: t0.Add(5 * time.Minute), Name: "n", Activity: "Thinking…"},
		{ID: "failed-new", State: agentinfo.StateFailed, Started: t0.Add(2 * time.Minute), Ended: t0.Add(9 * time.Minute), Name: "n"},
		{ID: "work-early", State: agentinfo.StateWorking, Started: t0.Add(time.Minute), Name: "n"},
		{ID: "asks", State: agentinfo.StateNeedsInput, Started: t0.Add(8 * time.Minute), Name: "n"},
		{ID: "paused", State: agentinfo.StatePaused, Started: t0, Name: "n"},
		{ID: "stopped", State: agentinfo.StateStopped, Started: t0, Ended: t0.Add(5 * time.Minute), Name: "n"},
	}
	rows := agentRows(infos, now)
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	want := []string{"asks", "work-early", "work-late"}
	if len(ids) != len(want) {
		t.Fatalf("ids = %v", ids)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("ids = %v, want %v", ids, want)
		}
	}
	if rows[1].Age != 9*time.Minute {
		t.Errorf("live age = %v, want 9m", rows[1].Age)
	}
	if rows[0].State != tui.AgentNeedsInput || rows[1].State != tui.AgentWorking {
		t.Errorf("states = %v, %v", rows[0].State, rows[1].State)
	}
}

func TestAgentRowsShowModelAndActivity(t *testing.T) {
	rows := agentRows([]agentinfo.Info{{ID: "a", Nick: "Mochi", Name: "Explore", Model: "claude-sonnet-4-5", State: agentinfo.StateWorking, Activity: "Read(a.go)", Detail: "private transcript"}}, time.Now())
	if len(rows) != 1 || rows[0].Name != "Mochi" || rows[0].Model != "Sonnet 4.5" || rows[0].Activity != "Read(a.go)" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestAgentActivityRendersLikeTheHeader(t *testing.T) {
	got := agentActivity("read", json.RawMessage(`{"path":"internal/tui/frame.go"}`))
	if got != "Read(internal/tui/frame.go)" {
		t.Errorf("activity = %q", got)
	}
}
