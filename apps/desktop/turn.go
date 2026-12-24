package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	outcomeCompleted  = "completed"
	outcomeUnfinished = "unfinished"
	outcomeLost       = "lost"
)

type step struct {
	id    string
	label string
	state string
}

// turn is one prompt with the reply to it, live or saved.
type turn struct {
	id       int
	runID    string
	prompt   string
	files    []string
	started  time.Time // on the window's clock, for the time a live turn takes
	sent     time.Time
	dated    *ui.Signal[string] // the date shown above the turn, or ""
	buffer   strings.Builder
	text     *ui.Signal[string]
	ends     *ui.Signal[[]int]
	done     *ui.Signal[bool]
	outcome  *ui.Signal[string]
	failure  *ui.Signal[string]
	elapsed  *ui.Signal[time.Duration]
	steps    *ui.Signal[[]step]
	steering *ui.Signal[[]string]
	expanded *ui.Signal[bool]
	// work is what an assistant started in projects from this turn.
	work *ui.Signal[[]runtime.ProjectWorkItem]
}

func newTurn(id int, prompt string) *turn {
	return &turn{
		id: id, prompt: prompt, text: ui.NewSignal(""), ends: ui.NewSignalFunc[[]int](nil, slices.Equal),
		done: ui.NewSignal(false), outcome: ui.NewSignal(""), failure: ui.NewSignal(""), elapsed: ui.NewSignal(time.Duration(0)),
		steps: ui.NewSignalFunc[[]step](nil, slices.Equal), steering: ui.NewSignalFunc[[]string](nil, slices.Equal), expanded: ui.NewSignal(false), dated: ui.NewSignal(""),
		work: ui.NewSignalFunc[[]runtime.ProjectWorkItem](nil, slices.Equal),
	}
}

func savedTurn(id int, item runtime.TurnItem) *turn {
	prompt := item.Prompt
	if item.ProjectSessionReply {
		prompt = ""
	}
	t := newTurn(id, prompt)
	t.runID = item.RunID
	t.sent = item.StartedAt
	t.work.Set(item.ProjectWork)
	t.setText(item.Answer)
	t.ends.Set(item.CommentaryEnds)
	t.outcome.Set(item.Outcome)
	t.done.Set(true)
	if item.ElapsedMS != nil {
		t.elapsed.Set(time.Duration(*item.ElapsedMS) * time.Millisecond)
	}
	var steps []step
	for i, a := range item.ActivitySummary {
		label := summaryLabel(a.Tool, a.Count)
		state := "finished"
		if a.Failed > 0 {
			label, state = fmt.Sprintf("%s, %d failed", label, a.Failed), "failed"
		}
		if a.Unknown > 0 {
			label, state = fmt.Sprintf("%s, %d with an unknown outcome", label, a.Unknown), "failed"
		}
		steps = append(steps, step{id: fmt.Sprint(i), label: label, state: state})
	}
	t.steps.Set(steps)
	var steering []string
	for _, message := range item.Steering {
		steering = append(steering, message.Content)
	}
	t.steering.Set(steering)
	for _, file := range item.Attachments {
		t.files = append(t.files, file.Name)
	}
	return t
}

func (t *turn) setText(text string) {
	t.buffer.Reset()
	t.buffer.WriteString(text)
	t.text.Set(text)
}

func (t *turn) apply(f wire.Frame) {
	if snap := f.Snapshot; snap != nil {
		t.setText(snap.Text)
		for i := range snap.Diagnostics {
			t.diagnostic(&snap.Diagnostics[i])
		}
		if snap.Result != nil {
			t.finish(snap.Result)
		}
		return
	}
	switch e := f.Event; e.Kind {
	case wire.EventRequest:
		t.part()
	case wire.EventText:
		t.buffer.WriteString(e.Text)
		t.text.Set(t.buffer.String())
	case wire.EventTool:
		if e.Tool != nil {
			t.operation(*e.Tool, "", "")
		}
	case wire.EventDiagnostic:
		t.diagnostic(e.Diagnostic)
	case wire.EventOutcome:
		if e.Result != nil {
			t.finish(e.Result)
		}
	default:
	}
}

// part ends the text so far as an update: another model request follows it. The
// result of the run replaces these ends with the recorded ones.
func (t *turn) part() {
	ends := t.ends.Peek()
	if n := t.buffer.Len(); n > 0 && (len(ends) == 0 || ends[len(ends)-1] < n) {
		t.ends.Set(append(slices.Clone(ends), n))
	}
}

func (t *turn) diagnostic(d *wire.Diagnostic) {
	if d != nil && d.Activity != nil && d.Activity.Operation != nil {
		op := d.Activity.Operation
		t.operation(op.Tool, op.Command, op.Path)
	}
}

func (t *turn) operation(tool wire.Tool, command, path string) {
	if tool.OperationID == "" {
		return
	}
	steps := slices.Clone(t.steps.Peek())
	i := slices.IndexFunc(steps, func(s step) bool { return s.id == tool.OperationID })
	if i < 0 {
		i = len(steps)
		steps = append(steps, step{id: tool.OperationID, label: toolLabel(tool.Name)})
	}
	if detail := cmp.Or(command, path, tool.ChangedPath); detail != "" {
		steps[i].label = toolLabel(tool.Name) + " " + firstLine(detail)
	}
	steps[i].state = tool.Phase
	if tool.Phase == "finished" && (tool.Outcome == "failed" || (tool.ExitCode != nil && *tool.ExitCode != 0)) {
		steps[i].state = "failed"
	}
	t.steps.Set(steps)
}

func (t *turn) finish(r *wire.Result) {
	t.ends.Set(r.CommentaryEnds)
	t.elapsed.Set(time.Duration(r.ElapsedMS) * time.Millisecond)
	if r.Failure != nil {
		t.failure.Set(r.Failure.Message)
	}
	t.outcome.Set(r.Outcome)
	t.done.Set(true)
}

// split separates the updates given while working from the final answer.
func split(text string, ends []int) (updates, answer string) {
	if len(ends) == 0 {
		return "", text
	}
	end := ends[len(ends)-1]
	if end <= 0 || end >= len(text) || !utf8.RuneStart(text[end]) {
		return "", text
	}
	return strings.TrimSpace(text[:end]), strings.TrimSpace(text[end:])
}

func (t *turn) answer() string {
	_, answer := split(t.text.Get(), t.ends.Get())
	return answer
}

func (t *turn) updates() string {
	updates, _ := split(t.text.Get(), t.ends.Get())
	return updates
}

func (t *turn) heading(now time.Time) string {
	if !t.done.Get() {
		return "Working for " + duration(now.Sub(t.started))
	}
	elapsed := duration(t.elapsed.Get())
	switch outcome := t.outcome.Get(); outcome {
	case outcomeCompleted:
		return "Worked for " + elapsed
	case "cancelled", "stopped":
		return "Stopped after " + elapsed
	case "failed":
		return "Failed after " + elapsed
	case outcomeUnfinished:
		return "No recorded outcome"
	case outcomeLost:
		return "Not following"
	default:
		return strings.ToUpper(outcome[:min(1, len(outcome))]) + outcome[min(1, len(outcome)):]
	}
}

func duration(d time.Duration) string {
	total := max(int(d.Round(time.Second)/time.Second), 0)
	switch {
	case total < 60:
		return fmt.Sprintf("%ds", total)
	case total < 3600:
		return fmt.Sprintf("%dm %ds", total/60, total%60)
	default:
		return fmt.Sprintf("%dh %dm", total/3600, total%3600/60)
	}
}

func firstLine(text string) string {
	line, _, more := strings.Cut(strings.TrimSpace(text), "\n")
	if more {
		line += " …"
	}
	return line
}

func toolLabel(tool string) string {
	switch tool {
	case "shell":
		return "Ran"
	case "read":
		return "Read"
	case "write", "edit":
		return "Edited"
	case "list", "find", "grep":
		return "Searched"
	case "ask_user":
		return "Asked you"
	default:
		return strings.ReplaceAll(tool, "_", " ")
	}
}

func summaryLabel(tool string, count int) string {
	noun := map[string]string{"shell": "command", "read": "file", "write": "file", "edit": "file"}[tool]
	switch {
	case noun == "":
		return fmt.Sprintf("%s ×%d", toolLabel(tool), count)
	case count == 1:
		return fmt.Sprintf("%s 1 %s", toolLabel(tool), noun)
	default:
		return fmt.Sprintf("%s %d %ss", toolLabel(tool), count, noun)
	}
}

func baseNames(paths []string) []string {
	names := make([]string, len(paths))
	for i, path := range paths {
		names[i] = filepath.Base(path)
	}
	return names
}
