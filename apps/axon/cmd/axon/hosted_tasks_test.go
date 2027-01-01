package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
)

func attachWithTaskPanel() *attachUI {
	a := &attachUI{term: &tui.Terminal{}, localHost: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80}
	a.tasks = &hostedTaskPanel{Tasks: tui.NewTasks()}
	a.tasks.Update([]tui.TaskRow{{ID: "bg-1", State: tui.TaskRunning}, {ID: "bg-2", State: tui.TaskDone}})
	return a
}

func TestHostedTasksOffersStopOnlyForRunningSelection(t *testing.T) {
	a := attachWithTaskPanel()
	if got := a.hostedTasksKeys(); !strings.Contains(got, "ctrl+x stop") {
		t.Fatalf("running command hint: %q", got)
	}
	a.key(tui.Key{Name: "down"})
	if got := a.hostedTasksKeys(); strings.Contains(got, "ctrl+x stop") {
		t.Fatalf("finished command hint: %q", got)
	}
}

func TestHostedTaskOutputEscapeReturnsToTaskList(t *testing.T) {
	a := attachWithTaskPanel()
	a.result = tui.NewResultView("Output", "Hello")
	a.key(tui.Key{Name: "esc"})
	if a.result != nil || a.tasks == nil {
		t.Fatal("Escape should close the output view and leave the task list open")
	}
}
