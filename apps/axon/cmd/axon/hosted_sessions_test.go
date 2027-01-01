package main

import (
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
)

func TestCompletionOffersEveryBuiltinOnce(t *testing.T) {
	a := attachUI{commands: hostBuiltins()}
	seen := make(map[string]int)
	for _, c := range a.slashCommands() {
		seen[c.Name]++
	}
	for _, c := range builtins {
		if seen[c.name] != 1 {
			t.Errorf("/%s occurs %d times in hosted completion, want once", c.name, seen[c.name])
		}
	}
}

func TestHostedAgentsOpensDuringRunWithoutSubmittingPrompt(t *testing.T) {
	a := attachUI{term: &tui.Terminal{}, running: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80}
	for _, r := range "/agents" {
		a.key(tui.Key{Rune: r})
	}
	a.key(tui.Key{Name: "enter"})
	if a.agentPanel == nil {
		t.Fatal("expected active agent panel")
	}
	a.key(tui.Key{Name: "esc"})
	if a.agentPanel != nil || !a.running {
		t.Fatal("Esc should close the agents panel without interrupting the run")
	}
}
