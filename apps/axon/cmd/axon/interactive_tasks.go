package main

import (
	"fmt"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

// taskRows are the rows of the /tasks panel: every background command in
// detach order, with its state and, before its command, its description.
func taskRows(jobs []core.JobInfo, now time.Time) []tui.TaskRow {
	rows := make([]tui.TaskRow, len(jobs))
	for i, j := range jobs {
		r := tui.TaskRow{ID: cleanLine(j.ID), Command: "$ " + cleanLine(j.Command)}
		if d := cleanLine(j.Description); d != "" {
			r.Command = d + "  " + r.Command
		}
		took := formatDuration(j.Ended.Sub(j.Started))
		switch j.State {
		case "running":
			r.State, r.Status = tui.TaskRunning, "running "+formatDuration(now.Sub(j.Started))
		case "exited":
			r.State, r.Status = tui.TaskDone, fmt.Sprintf("exited %d after %s", j.ExitCode, took)
			if j.ExitCode != 0 {
				r.State = tui.TaskFailed
			}
		case "timed_out":
			r.State, r.Status = tui.TaskFailed, "timed out after "+took
		case "killed":
			r.State, r.Status = tui.TaskStopped, "stopped after "+took
		case "failed":
			r.State, r.Status = tui.TaskFailed, "failed: "+cleanLine(j.Error)
		default:
			r.State, r.Status = tui.TaskStopped, cleanLine(j.State)
		}
		rows[i] = r
	}
	return rows
}
