package main

import (
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestTaskRows(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	jobs := []core.JobInfo{
		{ID: "bg-1", Command: "npm run dev", Description: "dev server", State: "running", Started: t0},
		{ID: "bg-2", Command: "make", State: "exited", ExitCode: 2, Started: t0, Ended: t0.Add(5 * time.Second)},
		{ID: "bg-3", Command: "sleep 9", State: "timed_out", Started: t0, Ended: t0.Add(2 * time.Minute)},
		{ID: "bg-4", Command: "go test", State: "exited", Started: t0, Ended: t0.Add(time.Second)},
		{ID: "bg-5", Command: "tail -f x", State: "killed", Started: t0, Ended: t0.Add(time.Second)},
		{ID: "bg-6", Command: "nope\x1b[31m", State: "failed", Error: "no shell"},
	}
	want := []tui.TaskRow{
		{ID: "bg-1", Command: "dev server  $ npm run dev", Status: "running 1m 30s", State: tui.TaskRunning},
		{ID: "bg-2", Command: "$ make", Status: "exited 2 after 5.0s", State: tui.TaskFailed},
		{ID: "bg-3", Command: "$ sleep 9", Status: "timed out after 2m 00s", State: tui.TaskFailed},
		{ID: "bg-4", Command: "$ go test", Status: "exited 0 after 1.0s", State: tui.TaskDone},
		{ID: "bg-5", Command: "$ tail -f x", Status: "stopped after 1.0s", State: tui.TaskStopped},
		{ID: "bg-6", Command: "$ " + cleanLine("nope\x1b[31m"), Status: "failed: no shell", State: tui.TaskFailed},
	}
	got := taskRows(jobs, t0.Add(90*time.Second))
	if len(got) != len(want) {
		t.Fatalf("got %d rows, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if len(taskRows(nil, t0)) != 0 {
		t.Error("no jobs should give no rows")
	}
}

// Without background commands, /tasks opens its panel with the empty state,
// like /agents, rather than writing a notice into the transcript.
func TestTasksOpensPanelWithoutJobs(t *testing.T) {
	a := attachWithTaskPanel()
	a.tasks.Update(taskRows(nil, time.Now()))
	if len(a.tasks.RenderMenu(80, 10)) == 0 {
		t.Fatal("empty tasks panel has no visible state")
	}
}
