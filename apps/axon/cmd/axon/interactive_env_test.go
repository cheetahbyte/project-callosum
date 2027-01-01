package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestLocalHintShowsEnvironmentRunKeysOrHelp(t *testing.T) {
	dim := func(s string) string { return tui.StyleDim + s + tui.StyleDimOff }
	a := &attachUI{editor: tui.NewEditor(nil)}
	if got, want := a.localHint(80), dim(envHint); got != want {
		t.Fatalf("idle hint = %q, want %q", got, want)
	}
	if got, want := a.localHint(len(envHint)-1), dim("? for shortcuts"); got != want {
		t.Fatalf("narrow idle hint = %q, want %q", got, want)
	}
	a.editor.SetText("draft")
	if got := a.localHint(len(envHint) - 1); got != "" {
		t.Fatalf("narrow hint with a draft = %q, want none", got)
	}
	a.running = true
	if got, want := a.localHint(80), dim("enter steer · alt+enter queue"); got != want {
		t.Fatalf("running hint = %q, want %q", got, want)
	}
	a.queued = []core.QueuedMessage{{Display: "next"}}
	if got := a.localHint(80); !strings.Contains(got, "alt+↑ edit queue") {
		t.Fatalf("running hint with a queue = %q", got)
	}
}

func TestDismissedRunOnCannotReopenOverAnotherPicker(t *testing.T) {
	current := tui.NewPicker("Model", nil)
	a := &attachUI{picker: current, screen: tui.NewScreen(nil), editor: tui.NewEditor(nil), width: 80}
	a.finishHostedRunOn(runOnResult{panel: tui.NewPicker("Run on", nil), items: []tui.Item{{Label: "Local"}}})
	if a.picker != current {
		t.Fatal("late Glia list displaced the active picker")
	}
}

func TestRunOnListShowsSandboxesAndNew(t *testing.T) {
	a := &attachUI{screen: tui.NewScreen(nil), editor: tui.NewEditor(nil), width: 80}
	a.openHostedRunOn([]tui.Item{{Label: "Loading sandboxes…"}}, func(tui.Item) {})
	items, err := runOnItems([]byte(`[{"id":"swift-fox"}]`))
	if err != nil {
		t.Fatal(err)
	}
	a.finishHostedRunOn(runOnResult{panel: a.picker, items: items})
	if got := strings.Join(a.picker.RenderMenu(100, 8), "\n"); !strings.Contains(got, "New sandbox") || !strings.Contains(got, "swift-fox") {
		t.Fatalf("missing environments: %s", got)
	}
}
