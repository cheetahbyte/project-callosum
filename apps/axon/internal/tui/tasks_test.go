package tui

import (
	"strings"
	"testing"
)

func taskFixture() []TaskRow {
	return []TaskRow{
		{ID: "bg-1", Command: "dev server  $ npm run dev", Status: "running 1m 30s", State: TaskRunning},
		{ID: "bg-2", Command: "$ make", Status: "exited 2 after 5.0s", State: TaskFailed},
		{ID: "bg-3", Command: "$ go test ./...", Status: "exited 0 after 1.0s", State: TaskDone},
	}
}

func TestTasksShowStateStatusAndCommand(t *testing.T) {
	p := NewTasks()
	p.Update(taskFixture())
	text := strings.Join(plainAll(p.RenderMenu(120, 10)), "\n")
	for _, want := range []string{"bg-1", "running 1m 30s", "dev server  $ npm run dev", "bg-2", "exited 2 after 5.0s", "$ make", "bg-3"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if title := plain(p.PanelTitle(120)); title != "Tasks · 1 running" {
		t.Errorf("title = %q", title)
	}
}

func TestTasksEmpty(t *testing.T) {
	p := NewTasks()
	if _, ok := p.Selected(); ok {
		t.Error("an empty panel has no selection")
	}
	text := strings.Join(plainAll(p.RenderMenu(60, 10)), "\n")
	if !strings.Contains(text, "No background commands.") {
		t.Errorf("empty panel = %s", text)
	}
	if title := plain(p.PanelTitle(60)); title != "Tasks · 0 running" {
		t.Errorf("title = %q", title)
	}
}

// A job that moves to the background or ends replaces the rows; the
// selection stays on the same command.
func TestTasksUpdateKeepsSelection(t *testing.T) {
	p := NewTasks()
	p.Update(taskFixture())
	p.Move(1)
	rows := append([]TaskRow{{ID: "bg-0", State: TaskRunning}}, taskFixture()...)
	rows[2].State, rows[2].Status = TaskDone, "exited 0 after 2.0s"
	p.Update(rows)
	if r, ok := p.Selected(); !ok || r.ID != "bg-2" || r.State != TaskDone {
		t.Fatalf("selected %+v, want bg-2 done", r)
	}
	p.Move(10)
	if r, _ := p.Selected(); r.ID != "bg-3" {
		t.Errorf("Move past the end selected %s", r.ID)
	}
	p.Update(taskFixture()[:1])
	if r, ok := p.Selected(); !ok || r.ID != "bg-1" {
		t.Errorf("after rows shrank, selected %+v", r)
	}
}

func TestTasksRowsFitNarrowPanels(t *testing.T) {
	for w := 1; w <= 120; w++ {
		p := NewTasks()
		p.Update(taskFixture())
		for _, row := range p.RenderMenu(w, 10) {
			if displayWidth(row) != w {
				t.Fatalf("width %d: %q", w, plain(row))
			}
		}
	}
}

func TestTasksScrollKeepsSelectionVisible(t *testing.T) {
	p := NewTasks()
	p.Update(taskFixture())
	p.Move(2)
	text := strings.Join(plainAll(p.RenderMenu(80, 2)), "\n")
	if !strings.Contains(text, "bg-3") || strings.Contains(text, "bg-1") {
		t.Errorf("window = %s", text)
	}
}
