package main

import (
	"cmp"
	"context"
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
	tool, detail string
	id           string
	label        string
	state        string
	count        int // operations it stands for, 0 for one
	failed       int
}

// turn is one prompt with the reply to it, live or saved.
type turn struct {
	commands  *ui.Signal[[]wire.CommandPreview]
	id        int
	runID     string
	prompt    string
	files     []string                             // optimistic display names, never paths
	sentFiles *ui.Signal[[]runtime.AttachmentItem] // metadata from a saved transcript
	outputs   *ui.Signal[[]runtime.AttachmentItem] // files the agent attached to the reply
	unlisted  *ui.Signal[bool]                     // the outputs could not be read
	previews  map[int]*picture                     // by output, so that scrolling back does not load again
	progress  *ui.Signal[*runtime.RunProgress]
	resumed   bool      // earlier steps may be unknown
	started   time.Time // on the window's clock, for the time a live turn takes
	sent      time.Time
	dated     *ui.Signal[string] // the date shown above the turn, or ""
	buffer    strings.Builder
	text      *ui.Signal[string]
	ends      *ui.Signal[[]int]
	done      *ui.Signal[bool]
	outcome   *ui.Signal[string]
	failure   *ui.Signal[string]
	elapsed   *ui.Signal[time.Duration]
	heard     *ui.Signal[time.Time] // last sign of work, on the window's clock
	steps     *ui.Signal[[]step]
	steering  *ui.Signal[[]string]
	expanded  *ui.Signal[bool]
	// work is what an assistant started in projects from this turn.
	work          *ui.Signal[[]runtime.ProjectWorkItem]
	handoffChecks int

	stopFollowing context.CancelFunc
}

func newTurn(id int, prompt string) *turn {
	return &turn{
		commands: ui.NewSignalFunc[[]wire.CommandPreview](nil, slices.Equal),
		progress: ui.NewSignal[*runtime.RunProgress](nil), id: id, prompt: prompt, heard: ui.NewSignal(time.Time{}), text: ui.NewSignal(""), ends: ui.NewSignalFunc[[]int](nil, slices.Equal),
		done: ui.NewSignal(false), outcome: ui.NewSignal(""), failure: ui.NewSignal(""), elapsed: ui.NewSignal(time.Duration(0)),
		steps: ui.NewSignalFunc[[]step](nil, slices.Equal), steering: ui.NewSignalFunc[[]string](nil, slices.Equal), expanded: ui.NewSignal(false), dated: ui.NewSignal(""),
		sentFiles: ui.NewSignalFunc[[]runtime.AttachmentItem](nil, slices.Equal),
		outputs:   ui.NewSignalFunc[[]runtime.AttachmentItem](nil, slices.Equal),
		unlisted:  ui.NewSignal(false), previews: map[int]*picture{},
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
	t.restoreReply(item)
	return t
}

func (t *turn) restoreReply(item runtime.TurnItem) {
	t.updateActivity(item)
	t.work.Set(item.ProjectWork)
	t.setText(item.Answer)
	t.ends.Set(item.CommentaryEnds)
	t.outcome.Set(item.Outcome)
	t.failure.Set(item.Failure)
	t.done.Set(true)
	if item.ElapsedMS != nil {
		t.elapsed.Set(time.Duration(*item.ElapsedMS) * time.Millisecond)
	}
	t.sentFiles.Set(slices.Clone(item.Attachments))
	t.outputs.Set(slices.Clone(item.Outputs))
}

func (t *turn) updateActivity(item runtime.TurnItem) {
	t.progress.Set(item.Progress)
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
		steps = append(steps, step{tool: a.Tool, id: fmt.Sprint(i), label: label, state: state, count: a.Count, failed: a.Failed + a.Unknown})
	}
	t.steps.Set(steps)
	var steering []string
	for _, message := range item.Steering {
		steering = append(steering, message.Content)
	}
	t.steering.Set(steering)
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
		if op.Command != "" && (op.Name == "shell" || op.Name == "computer_shell") {
			t.commands.Set(wire.UpdateCommands(t.commands.Peek(), op.OperationID, op.Command, op.PreviewTruncated, op.Phase == "finished"))
		}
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
		steps = append(steps, step{tool: tool.Name, id: tool.OperationID, label: toolLabel(tool.Name)})
	}
	if detail := cmp.Or(command, path, tool.ChangedPath); detail != "" {
		steps[i].detail = firstLine(detail)
		steps[i].label = toolLabel(tool.Name) + " " + firstLine(detail)
	}
	steps[i].state = tool.Phase
	if tool.Phase == "finished" && (tool.Outcome == "failed" || (tool.ExitCode != nil && *tool.ExitCode != 0)) {
		steps[i].state, steps[i].failed = "failed", 1
	}
	t.steps.Set(steps)
}

func (t *turn) loseContact(message string) {
	t.commands.Set(nil)
	t.failure.Set(message)
	t.outcome.Set(outcomeLost)
	t.done.Set(true)
}

func (t *turn) finish(r *wire.Result) {
	t.commands.Set(nil)
	t.expanded.Set(false)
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

const showActivityAfter = 30 * time.Second

func (t *turn) status(now time.Time) string {
	text := t.heading(now)
	if t.done.Get() {
		return text
	}
	if steps := t.steps.Get(); len(steps) > 0 {
		text = steps[len(steps)-1].title()
	}
	if heard := t.heard.Get(); !heard.IsZero() && now.Sub(heard) >= showActivityAfter {
		text += " · last activity " + duration(now.Sub(heard)) + " ago"
	}
	return text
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
		if p := t.progress.Get(); p != nil {
			return progressLabel(*p, now)
		}
		return "Run status unavailable"
	case outcomeLost:
		return "Disconnected, checking for the run"
	case "interrupted":
		return "Interrupted: the runtime stopped before this finished"
	default:
		return strings.ToUpper(outcome[:min(1, len(outcome))]) + outcome[min(1, len(outcome)):]
	}
}

func progressLabel(p runtime.RunProgress, now time.Time) string {
	label := "Working"
	switch {
	case p.Tool == "shell":
		label = "Running a command"
	case p.Tool != "":
		label = "Using " + strings.TrimSpace(p.Tool+" "+p.Action)
	case p.Requesting:
		label = "Waiting for the model"
	}
	if now.Sub(p.LastActivity) >= 10*time.Minute {
		label += " · No new activity for " + duration(now.Sub(p.LastActivity))
	}
	return label + " · Last activity at " + p.LastActivity.Local().Format("15:04:05")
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
	case attachTool:
		return "Attached"
	default:
		return strings.ReplaceAll(tool, "_", " ")
	}
}

func summaryLabel(tool string, count int) string {
	noun := map[string]string{"shell": "command", "read": "file", "write": "file", "edit": "file", attachTool: "file"}[tool]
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

func (x step) title() string {
	running := x.state == "started" || x.state == "running"
	if x.state == "failed" {
		return x.label
	}
	switch x.tool {
	case "shell":
		return x.commandTitle(running)
	case "read", "write", "edit":
		return x.fileTitle(running)
	case attachTool:
		if running {
			return "Attaching a file"
		}
		if x.count == 0 {
			return "Attached a file"
		}
	case "grep", "find", "list":
		if running {
			return "Searching files"
		}
	}
	return x.label
}

func (x step) commandTitle(running bool) string {
	tests := x.detail == "go test" || strings.HasPrefix(x.detail, "go test ")
	switch {
	case tests && running:
		return "Running tests"
	case tests:
		return "Ran tests"
	case running:
		return "Running a command"
	case x.detail != "":
		return "Ran a command"
	default:
		return x.label
	}
}

func (x step) fileTitle(running bool) string {
	if x.detail == "" {
		return x.label
	}
	verb := toolLabel(x.tool)
	if running {
		verb = "Editing"
		if x.tool == "read" {
			verb = "Reading"
		}
	}
	return verb + " " + filepath.Base(x.detail)
}

// summarize says in one line what the steps did, as "Edited a file, ran 14
// commands".
func summarize(steps []step) string {
	type kind struct{ tools, one, many string }
	kinds := []kind{
		{"edit write", "edited a file", "edited %d files"},
		{"read", "read a file", "read %d files"},
		{"list find grep", "searched files", "searched files %d times"},
		{"shell", "ran a command", "ran %d commands"},
		{attachTool, "attached a file", "attached %d files"},
		{"", "used another tool", "used %d other tools"},
	}
	counts, failed := make([]int, len(kinds)), 0
	for _, x := range steps {
		k := slices.IndexFunc(kinds, func(k kind) bool { return k.tools == "" || slices.Contains(strings.Fields(k.tools), x.tool) })
		counts[k] += max(1, x.count)
		failed += x.failed
	}
	var parts []string
	for i, n := range counts {
		switch {
		case n == 1:
			parts = append(parts, kinds[i].one)
		case n > 1:
			parts = append(parts, fmt.Sprintf(kinds[i].many, n))
		}
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", failed))
	}
	line := strings.Join(parts, ", ")
	return strings.ToUpper(line[:min(1, len(line))]) + line[min(1, len(line)):]
}
