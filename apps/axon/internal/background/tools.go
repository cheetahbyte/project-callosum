package background

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

func init() {
	tools.Register(stopTool{})
	tools.Register(outputTool{})
}

const stopSchema = `{
  "type": "object",
  "properties": {
    "task_id": {"type": "string", "description": "Id of the background command, for example bg-1."}
  },
  "required": ["task_id"]
}`

type stopTool struct{}

func (stopTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "task_stop",
		Description: "Stop a background command started by bash, including its child processes.",
		Schema:      json.RawMessage(stopSchema),
	}
}

func (stopTool) Run(_ context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		ID string `json:"task_id"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("task_stop input is invalid: " + err.Error())
	}
	if env.Jobs == nil {
		return core.ErrorResult("Background commands are not available here.")
	}
	if env.Jobs.Kill(a.ID) {
		return core.TextResult("Stopped " + a.ID + ".")
	}
	var ids []string
	for _, j := range env.Jobs.List() {
		if j.State == "running" {
			ids = append(ids, j.ID)
		}
	}
	list := strings.Join(ids, ", ")
	if list == "" {
		list = "none"
	}
	return core.ErrorResult(fmt.Sprintf("%s is not a running background command. Running: %s.", a.ID, list))
}

const outputSchema = `{
  "type": "object",
  "properties": {
    "task_id": {"type": "string", "description": "Id of a background command (e.g. bg-1). Omit to list all background commands."},
    "tail_lines": {"type": "number", "description": "Number of trailing output lines to return when task_id is set (default 60)."}
  }
}`

type outputTool struct{}

func (outputTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "task_output",
		Description: "List background commands or inspect one Bash job. Returns immediately. In interactive sessions, if blocked on a job, report it as pending and end the turn. Resume on exit notification; do not poll.",
		Schema:      json.RawMessage(outputSchema),
	}
}

func (outputTool) Run(_ context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	var a struct {
		ID        string   `json:"task_id"`
		TailLines *float64 `json:"tail_lines"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("task_output input is invalid: " + err.Error())
	}
	if env.Jobs == nil {
		return core.ErrorResult("Background commands are not available here.")
	}
	jobs := env.Jobs.List()
	if a.ID == "" {
		if len(jobs) == 0 {
			return core.TextResult("No background commands.")
		}
		var b strings.Builder
		for i, j := range jobs {
			if i > 0 {
				b.WriteByte('\n')
			}
			end := j.Ended
			if end.IsZero() {
				end = time.Now()
			}
			label := j.Description
			if label == "" {
				label = j.Command
			}
			fmt.Fprintf(&b, "%s [%s, %s] %s", j.ID, j.State, formatDuration(end.Sub(j.Started)), label)
			if j.State == "exited" {
				fmt.Fprintf(&b, " (exit %d)", j.ExitCode)
			}
		}
		return core.TextResult(b.String())
	}
	var found *core.JobInfo
	for i := range jobs {
		if jobs[i].ID == a.ID {
			found = &jobs[i]
			break
		}
	}
	if found == nil {
		return core.ErrorResult(fmt.Sprintf("Unknown background command %q.", a.ID))
	}
	lines := 60
	if a.TailLines != nil && *a.TailLines > 0 {
		lines = int(*a.TailLines)
	}
	end := found.Ended
	if end.IsZero() {
		end = time.Now()
	}
	var header strings.Builder
	fmt.Fprintf(&header, "%s: %s (%s)", found.ID, found.State, formatDuration(end.Sub(found.Started)))
	if found.State == "exited" {
		fmt.Fprintf(&header, ", exit code %d", found.ExitCode)
	}
	if found.LogPath != "" {
		fmt.Fprintf(&header, "\nLog: %s", found.LogPath)
	}
	if found.LogPath == "" {
		return core.TextResult(header.String())
	}
	data, err := os.ReadFile(found.LogPath)
	if err != nil {
		return core.TextResult(header.String() + "\n(output unreadable: " + err.Error() + ")")
	}
	tail := tailOf(string(data), lines)
	if tail == "" {
		return core.TextResult(header.String() + "\n\n(no output yet)")
	}
	return core.TextResult(header.String() + "\n\n" + tail)
}

func tailOf(output string, maxLines int) string {
	return truncate.Tail(strings.TrimRightFunc(output, unicode.IsSpace), maxLines, truncate.MaxBytes).Text
}

func formatDuration(d time.Duration) string {
	seconds := int64(math.Floor(d.Seconds() + 0.5))
	if seconds < 60 {
		return fmt.Sprintf("%ds", seconds)
	}
	minutes := seconds / 60
	if minutes < 60 {
		return fmt.Sprintf("%dm %ds", minutes, seconds%60)
	}
	return fmt.Sprintf("%dh %dm", minutes/60, minutes%60)
}
