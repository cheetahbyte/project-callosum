package main

import (
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestHostedModelPickerSelectsCurrentModel(t *testing.T) {
	a := attachUI{localHost: true, state: terminalapi.StateResult{Model: "second/model"}}
	a.applyModelCatalog(terminalapi.ModelCatalog{Models: []string{"first/model", "second/other", "second/model"}})
	a.openModelPicker()
	item, done := a.picker.Handle(tui.Key{Name: "enter"})
	if !done || item == nil || item.Value != "second/model" {
		t.Fatalf("model picker selected %+v; want second/model", item)
	}
}

func TestHostedScopedPickerKeepsUnavailableMarksEditable(t *testing.T) {
	a := attachUI{localHost: true, state: terminalapi.StateResult{Model: "demo/current"}}
	a.applyModelCatalog(terminalapi.ModelCatalog{Models: []string{"demo/current"}, Scoped: []string{"removed/model"}})
	a.hostedScoped()
	marked := a.picker.Marked()
	if len(marked) != 1 || marked[0].Value != "removed/model" {
		t.Fatalf("scoped selection = %+v; want removed/model", marked)
	}
}

func TestHostedEffortPickerSelectsCurrentLevel(t *testing.T) {
	levels := []string{"off", "low", "high"}
	a := attachUI{localHost: true, state: terminalapi.StateResult{Levels: levels, Thinking: "high"}}
	a.openEffortPicker()
	item, done := a.picker.Handle(tui.Key{Name: "enter"})
	if !done || item == nil || item.Value != "high" {
		t.Fatalf("effort picker selected %+v; want high", item)
	}
}
