package main

import (
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/agentinfo"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestHostedAgentsPanelAgesAdvanceFromHostSnapshot(t *testing.T) {
	rows := hostedAgentRows([]terminalapi.HostedAgent{{ID: "remote", State: agentinfo.StateWorking, AgeMS: 2000}}, time.Now(), 3*time.Second)
	if len(rows) != 1 || rows[0].Age != 5*time.Second {
		t.Fatalf("panel rows = %+v, want a 5s old agent", rows)
	}
}

func TestHostedAgentsStripKeepsWorkersBelowTheirLead(t *testing.T) {
	rows := hostedAgentStrip([]terminalapi.HostedAgent{
		{ID: "a", Name: "Lead", State: agentinfo.StateWorking, CanDelegate: true},
		{ID: "w", ParentID: "a", Name: "Child", State: agentinfo.StateNeedsInput, Activity: "Which path?"},
		{ID: "orphan", ParentID: "finished", Name: "Other", State: agentinfo.StateWorking},
	}, 0, "*")
	if len(rows) != 3 || rows[0].Name != "Lead" || rows[1].Name != "Child" || rows[1].Depth != 1 || rows[2].Depth != 0 {
		t.Fatalf("strip did not group active agents: %+v", rows)
	}
	if rows[1].State != tui.StripNeedsInput || rows[1].Activity != "asks: Which path?" {
		t.Fatalf("strip did not mark the waiting worker: %+v", rows[1])
	}
}

func TestAgentLaunchUpdatesOverviewWithoutRuntimePush(t *testing.T) {
	a, h := btwUI(t)
	a.running = true
	a.screen = tui.NewScreen(a.term)
	a.screen.EndStart()
	a.segments = []string{"subagents"}
	a.event(core.Event{Kind: core.EvToolEnd, Call: &core.Block{Name: "Agent", CallID: "launch"}})
	reply := func(method string, result any) {
		t.Helper()
		var req struct {
			ID     int
			Method string
		}
		if err := h.dec.Decode(&req); err != nil || req.Method != method {
			t.Fatalf("want %s, got %+v (%v)", method, req, err)
		}
		h.send(map[string]any{"id": req.ID, "result": result})
	}
	reply("agents", map[string]any{"agents": []terminalapi.HostedAgent{{ID: "worker", Name: "Fig", State: agentinfo.StateWorking}}})
	a.event(core.Event{Kind: core.EvToolEnd, Call: &core.Block{Name: "Agent", CallID: "second"}})
	reply("state", map[string]any{})
	nextRPCResult(t, a).fn()
	reply("agents", map[string]any{"agents": []terminalapi.HostedAgent{{ID: "worker", Name: "Fig", State: agentinfo.StateWorking}, {ID: "second", Name: "Nori", State: agentinfo.StateWorking}}})
	reply("state", map[string]any{})
	nextRPCResult(t, a).fn()
	if got := a.statusLine(120); !strings.Contains(got, "2 subagents") {
		t.Fatalf("missing running worker in %q", got)
	}
}

func TestLiveResultWaitDoesNotRepeatAgentIDInTranscript(t *testing.T) {
	a := hostedShortcutUI()
	a.event(core.Event{Kind: core.EvToolStart, Call: &core.Block{Name: "get_subagent_result", CallID: "wait", Args: []byte(`{"agent_id":"abc","wait":true}`)}})
	before := a.screen.NextSeq()
	a.event(core.Event{Kind: core.EvNotice, Text: "Waiting for agent abc."})
	if a.screen.NextSeq() != before {
		t.Fatal("duplicate wait notice in transcript")
	}
}
