package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// activityEnv set to "stderr" adds private live previews to the stderr of a
// streamed run, one "activity JSON" line each, for the program that started
// it. An older command ignores it.
const activityEnv = "CALLOSUM_ACTIVITY"

type activityView struct {
	Version   int    `json:"version"`
	Run       string `json:"run,omitempty"`
	ParentRun string `json:"parent_run,omitempty"`
	// Totals of the run so far, or one operation.
	Requests     int                `json:"requests,omitempty"`
	Usage        *activityUsage     `json:"usage,omitempty"`
	UsagePartial bool               `json:"usage_partial,omitempty"`
	Operation    *activityOperation `json:"operation,omitempty"`
}

type activityUsage struct {
	Input      int `json:"input"`
	Output     int `json:"output"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
}

type activityOperation struct {
	ID          string `json:"id"`
	Parent      string `json:"parent,omitempty"`
	Tool        string `json:"tool"`
	Action      string `json:"action,omitempty"`
	Phase       string `json:"phase"`
	Outcome     string `json:"outcome,omitempty"`
	ElapsedMS   int64  `json:"elapsed_ms"`
	ShellStatus string `json:"shell_status,omitempty"`
	ExitCode    *int   `json:"exit_code,omitempty"`
	Command     string `json:"command,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	Path        string `json:"path,omitempty"`
	Stdout      string `json:"stdout,omitempty"`
	Stderr      string `json:"stderr,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// streamNotice shows an event of a streamed run on errOut: a preview the
// client asked for as JSON, anything else as notice does.
func streamNotice(errOut io.Writer, e runtime.Event) {
	if e.Kind == runtime.EventProgress && e.Progress.Kind == inference.EventActivity {
		writeActivity(errOut, e)
		return
	}
	notice(errOut, e)
}

func writeActivity(errOut io.Writer, e runtime.Event) {
	a := e.Progress.Activity
	view := activityView{Version: 1, Run: e.RunID, ParentRun: e.ParentRunID, Requests: a.Requests, UsagePartial: a.UsagePartial}
	if u := a.Usage; u != nil {
		view.Usage = &activityUsage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
	}
	if op := a.Operation; op != nil {
		view.Operation = &activityOperation{
			ID: op.OperationID, Parent: op.ParentID, Tool: op.Name, Action: op.Action, Phase: string(op.Phase), Outcome: string(op.Outcome),
			ElapsedMS: op.Elapsed.Milliseconds(), ShellStatus: op.ShellStatus, ExitCode: op.ExitCode,
			Command: op.Command, Cwd: op.Cwd, Path: op.Path, Stdout: op.Stdout, Stderr: op.Stderr, Truncated: op.PreviewTruncated,
		}
	}
	if data, err := json.Marshal(view); err == nil {
		_, _ = fmt.Fprintf(errOut, "activity %s\n", data)
	}
}
