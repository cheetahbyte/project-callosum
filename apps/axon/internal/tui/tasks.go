package tui

import "fmt"

// TaskState is how a background command's row is marked.
type TaskState int

const (
	// TaskRunning indicates that the background command is still running.
	TaskRunning TaskState = iota
	// TaskDone indicates that the background command exited with code 0.
	TaskDone
	// TaskFailed indicates a non-zero exit, timeout, or start failure.
	TaskFailed
	// TaskStopped indicates that the command was killed.
	TaskStopped
)

// TaskRow is one background command as the /tasks panel shows it: its id,
// its state in a few words, and what it runs.
type TaskRow struct {
	ID, Command, Status string
	State               TaskState
}

const taskIDMax, taskStatusMax = 10, 28

// Tasks is the panel of the session's background commands, running and
// finished, for reading their output and stopping them.
type Tasks struct {
	rows     []TaskRow
	sel, top int
}

// NewTasks returns an empty background command panel.
func NewTasks() *Tasks { return &Tasks{} }

// Update replaces the rows, keeping the selection on the same command.
func (p *Tasks) Update(rows []TaskRow) {
	id := ""
	if r, ok := p.Selected(); ok {
		id = r.ID
	}
	p.rows = rows
	p.sel = min(p.sel, max(0, len(rows)-1))
	for i, r := range rows {
		if r.ID == id {
			p.sel = i
		}
	}
}

// Move shifts the selection by d rows, stopping at either end.
func (p *Tasks) Move(d int) { p.sel = max(0, min(len(p.rows)-1, p.sel+d)) }

// Selected returns the selected command and reports whether there is one.
func (p *Tasks) Selected() (TaskRow, bool) {
	if p.sel < 0 || p.sel >= len(p.rows) {
		return TaskRow{}, false
	}
	return p.rows[p.sel], true
}

// PanelTitle returns the panel title with the number of running commands.
func (p *Tasks) PanelTitle(int) string {
	running := 0
	for _, r := range p.rows {
		if r.State == TaskRunning {
			running++
		}
	}
	return styleBold + "Tasks" + styleBoldOff + styleDim + fmt.Sprintf(" · %d running", running) + styleDimOff
}

func taskDot(s TaskState) string {
	switch s {
	case TaskRunning:
		return StyleAccent + "●" + StyleFgOff
	case TaskDone:
		return styleGreenFg + "●" + StyleFgOff
	case TaskFailed:
		return StyleError + "●" + StyleFgOff
	case TaskStopped:
		return styleDim + "○" + styleDimOff
	}
	return styleDim + "○" + styleDimOff
}

// RenderMenu draws the visible command rows at the given width and row limit.
func (p *Tasks) RenderMenu(width, maxRows int) []string {
	l := newPanelLayout(max(1, width))
	if maxRows < 1 {
		return nil
	}
	if len(p.rows) == 0 {
		return []string{l.text(styleDim + "No background commands." + styleDimOff)}
	}
	idW, statusW := 0, 0
	for _, r := range p.rows {
		idW = max(idW, displayWidth(escapeAll(r.ID)))
		statusW = max(statusW, displayWidth(escapeAll(r.Status)))
	}
	idW, statusW = min(idW, taskIDMax), min(statusW, taskStatusMax)
	avail := min(len(p.rows), maxRows)
	p.top = scrollWindow(p.sel, p.top, len(p.rows), avail)
	es := make([]panelEntry, 0, avail)
	for i := p.top; i < p.top+avail; i++ {
		r := p.rows[i]
		es = append(es, panelEntry{file: func(w int, sel bool) string {
			id := truncate(escapeAll(r.ID), idW)
			id += spaces(idW - displayWidth(id))
			if sel {
				id = StyleAccent + styleBold + id + styleBoldOff + StyleFgOff
			}
			s := taskDot(r.State) + " " + id
			st := truncate(escapeAll(r.Status), statusW)
			st += spaces(statusW - displayWidth(st))
			switch r.State {
			case TaskFailed:
				st = StyleError + st + StyleFgOff
			case TaskRunning, TaskDone, TaskStopped:
				st = styleDim + st + styleDimOff
			}
			s += spaces(menuGap) + st
			if cmdW := w - displayWidth(s) - menuGap; cmdW > 0 {
				s += spaces(menuGap) + truncate(escapeAll(r.Command), cmdW)
			}
			return truncate(s, w)
		}})
	}
	return l.entries(es, p.sel-p.top, p.top > 0, p.top+avail < len(p.rows), false)
}
