package main

import (
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestOpenQuestionTakesOverFromOpenPanels(t *testing.T) {
	a := &attachUI{
		picker: tui.NewPicker("Model", nil), pick: func(tui.Item) {},
		menu: tui.NewPicker("", nil), help: tui.NewHelp(helpRows),
		result: tui.NewTextPanel("Result", func(int) []string { return nil }),
		tasks:  &hostedTaskPanel{Tasks: tui.NewTasks()},
	}
	a.agentPanel = tui.NewAgents()
	seq := a.resultSeq
	q := &terminalapi.QuestionEvent{QuestionID: "q1", Question: "Proceed?", Choices: []core.Choice{{Label: "Yes"}}}
	a.openQuestion(q)
	if a.question != q || a.choice == nil {
		t.Fatal("the question is not open")
	}
	if a.picker != nil || a.pick != nil || a.menu != nil || a.help != nil || a.result != nil || a.tasks != nil || a.agentPanel != nil {
		t.Fatal("a panel stayed open over the question and would take its keys")
	}
	if a.resultSeq == seq {
		t.Fatal("a pending tool result could still cover the question")
	}
	a.closeQuestion()
	if a.question != nil || a.choice != nil {
		t.Fatal("the question stayed open")
	}
}

func TestOpenSearchClosesTheCompletionMenu(t *testing.T) {
	a := &attachUI{screen: tui.NewScreen(nil), menu: tui.NewPicker("", nil)}
	a.openSearch()
	if !a.screen.Searching() || a.menu != nil {
		t.Fatalf("searching %v with menu %v", a.screen.Searching(), a.menu)
	}
}

func TestPasteFailureHintCountsTheRest(t *testing.T) {
	cases := map[string][]string{
		"":                          nil,
		"Not an image":              {"not an image"},
		"Too large (+2 more)":       {"too large", "x", "y"},
		"Unreadable file (+1 more)": {"unreadable file", "x"},
	}
	for want, failed := range cases {
		if got := pasteFailureHint(failed); got != want {
			t.Errorf("pasteFailureHint(%q) = %q, want %q", failed, got, want)
		}
	}
}
