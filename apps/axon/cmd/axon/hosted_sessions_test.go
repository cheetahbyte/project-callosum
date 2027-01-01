package main

import (
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/rpc"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestHostedResumeSelectsEarlierSessionByID(t *testing.T) {
	root := t.TempDir()
	t.Setenv("AXON_HOME", root)
	dir := t.TempDir()
	saved := func(name string) string {
		l := session.Create(root, dir, "")
		if err := l.Append(session.Entry{Kind: session.KindMessage, Message: &core.Message{Role: core.RoleUser, Blocks: []core.Block{{Type: core.BlockText, Text: name}}}}); err != nil {
			t.Fatal(err)
		}
		return l.ID()
	}
	earlier, current := saved("first"), saved("current")
	a := attachUI{client: axonSession{}, term: &tui.Terminal{}, localHost: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80, state: terminalapi.StateResult{SessionID: current, SessionCwd: dir, Cwd: t.TempDir()}}
	for _, r := range "/resume" {
		a.key(tui.Key{Rune: r})
	}
	a.key(tui.Key{Name: "enter"})
	if a.picker == nil {
		t.Fatal("/resume did not open the session picker")
	}
	a.key(tui.Key{Name: "enter"})
	if a.switchTo == nil || a.switchTo.id != earlier {
		t.Fatalf("picked %+v, want earlier session %s", a.switchTo, earlier)
	}
}

func TestLocalHostOffersEveryInteractiveCommand(t *testing.T) {
	a := attachUI{localHost: true, commands: rpc.BuiltinCommands()}
	a.localSettings.ChangeDirectory = true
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
	a := attachUI{term: &tui.Terminal{}, localHost: true, running: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80}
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
