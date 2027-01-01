package main

import (
	"context"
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

type agentReads struct {
	coreSession
	reads  chan string
	agents chan []terminalapi.HostedAgent
	states chan terminalapi.StateResult
}

func (s agentReads) Agents(context.Context) ([]terminalapi.HostedAgent, error) {
	s.reads <- "agents"
	return <-s.agents, nil
}

func (s agentReads) State(context.Context) (terminalapi.StateResult, error) {
	s.reads <- "state"
	return <-s.states, nil
}

func TestAgentLaunchUpdatesOverviewWithoutRuntimePush(t *testing.T) {
	a := hostedShortcutUI()
	t.Cleanup(a.stopTick)
	s := agentReads{reads: make(chan string, 4), agents: make(chan []terminalapi.HostedAgent), states: make(chan terminalapi.StateResult)}
	a.client = s
	a.running = true
	a.screen = tui.NewScreen(a.term)
	a.screen.EndStart()
	a.segments = []string{"subagents"}
	expect := func(want string) {
		t.Helper()
		if got := callosumReceive(t, s.reads, "read of "+want); got != want {
			t.Fatalf("read %s, want %s", got, want)
		}
	}
	fig := terminalapi.HostedAgent{ID: "worker", Name: "Fig", State: agentinfo.StateWorking}
	nori := terminalapi.HostedAgent{ID: "second", Name: "Nori", State: agentinfo.StateWorking}
	a.event(core.Event{Kind: core.EvToolEnd, Call: &core.Block{Name: "Agent", CallID: "launch"}})
	expect("agents")
	s.agents <- []terminalapi.HostedAgent{fig}
	a.event(core.Event{Kind: core.EvToolEnd, Call: &core.Block{Name: "Agent", CallID: "second"}})
	expect("state")
	s.states <- terminalapi.StateResult{}
	nextRPCResult(t, a).fn()
	expect("agents")
	s.agents <- []terminalapi.HostedAgent{fig, nori}
	expect("state")
	s.states <- terminalapi.StateResult{}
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
