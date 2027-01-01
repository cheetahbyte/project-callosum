package main

import (
	"testing"

	"github.com/cheetahbyte/axon/internal/agentinfo"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestProgramStatusFollowsBackgroundRuntime(t *testing.T) {
	a := hostedShortcutUI()
	t.Cleanup(a.stopTick)
	update := func(jobs int, agents ...terminalapi.HostedAgent) {
		t.Helper()
		a.notify(terminalapi.Notification{Type: "runtime_changed", Runtime: &terminalapi.RuntimeState{RunningJobs: jobs, Agents: agents}})
	}
	check := func(want tui.Status) {
		t.Helper()
		if got := a.programStatus(); got != want {
			t.Errorf("program status = %+v, want %+v", got, want)
		}
	}
	worker := terminalapi.HostedAgent{ID: "worker", State: agentinfo.StateWorking}
	a.notify(terminalapi.Notification{Type: "operation_started", OpStarted: &terminalapi.OperationStarted{OperationID: "root"}})
	update(2, worker)
	a.notify(terminalapi.Notification{Type: "operation_finished", OpFinished: &terminalapi.OperationFinished{Outcome: "completed"}})
	check(tui.Status{State: "working", Msg: "2 background jobs and 1 subagent running"})

	// A cancelled job leaves the host's active snapshot.
	update(1, worker)
	check(tui.Status{State: "working", Msg: "1 background job and 1 subagent running"})

	// The subagent settles, but the job is still active.
	update(1)
	check(tui.Status{State: "working", Msg: "1 background job running"})
	if a.tick != nil {
		t.Error("background jobs alone should not animate the terminal")
	}
	update(0)
	check(tui.Status{State: "done"})

	update(0, worker)
	check(tui.Status{State: "working", Msg: "1 subagent running"})
	update(0)
	check(tui.Status{State: "done"})
	if a.tick != nil {
		t.Error("the last subagent's departure should stop animation")
	}

	// Acknowledgement clears the saved outcome, not the background activity.
	update(1)
	a.key(tui.Key{Rune: 'x'})
	check(tui.Status{State: "working", Msg: "1 background job running"})
	update(0)
	check(tui.Status{State: "idle"})
	if a.tick != nil {
		t.Error("terminal should not animate at idle")
	}
}

func TestProgramStatusPrecedence(t *testing.T) {
	done := tui.Status{State: "done", Msg: "All set."}
	failed := tui.Status{State: "error", Msg: "boom"}
	tests := []struct {
		name      string
		u         *attachUI
		jobs      int
		subagents int
		want      tui.Status
	}{
		{"subagent takes precedence over done", &attachUI{outcome: done}, 0, 1,
			tui.Status{State: "working", Msg: "1 subagent running"}},
		{"subagents with no outcome", &attachUI{}, 0, 3,
			tui.Status{State: "working", Msg: "3 subagents running"}},
		{"job takes precedence over error", &attachUI{outcome: failed}, 1, 0,
			tui.Status{State: "working", Msg: "1 background job running"}},
		{"question takes precedence over foreground and background work", &attachUI{running: true, choice: tui.NewChoice(core.Prompt{Question: "Deploy?"})}, 1, 2,
			tui.Status{State: "blocked", Kind: "question", Msg: "Deploy?"}},
		{"foreground task takes precedence over background work", &attachUI{running: true, task: "Reading files"}, 1, 2,
			tui.Status{State: "working", Msg: "Reading files"}},
		{"saved error with no work", &attachUI{outcome: failed}, 0, 0, failed},
		{"nothing running and no outcome is idle", &attachUI{}, 0, 0, tui.Status{State: "idle"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.u.state.RunningJobs, tt.u.state.RunningSubagents = tt.jobs, tt.subagents
			if got := tt.u.programStatus(); got != tt.want {
				t.Errorf("program status = %+v, want %+v", got, tt.want)
			}
		})
	}
}
