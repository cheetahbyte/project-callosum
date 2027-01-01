package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func hostBuiltins() []terminalapi.SlashCommand {
	var out []terminalapi.SlashCommand
	for _, c := range builtins {
		out = append(out, terminalapi.SlashCommand{Name: c.name, Description: c.desc, Kind: "builtin"})
	}
	return out
}

func hostedCommands() []terminalapi.SlashCommand {
	return append(hostBuiltins(),
		terminalapi.SlashCommand{Name: "review", Description: "t", Kind: "template", Args: "complete"},
		terminalapi.SlashCommand{Name: "skill:issue", Description: "Draft an issue\nsecond line", Kind: "skill", Args: "complete"})
}

func TestRemoteCommandsAreGone(t *testing.T) {
	a := &attachUI{}
	for _, name := range []string{"remote", "local", "remote:feat/x", "local:feat/x", "preview"} {
		if a.runCommand(name, "") {
			t.Errorf("/%s is still a command", name)
		}
	}
	for _, it := range a.completionItems(true) {
		if strings.HasPrefix(it.Value, "/remote") || strings.HasPrefix(it.Value, "/local") || it.Value == "/preview" {
			t.Errorf("completion still offers %s", it.Value)
		}
	}
}

type readOnlySession struct {
	coreSession
	asked chan bool
}

func (s readOnlySession) SetReadOnly(_ context.Context, readOnly bool) error {
	s.asked <- readOnly
	return nil
}

func TestReadOnlyCommandTogglesWithoutQueueing(t *testing.T) {
	a := hostedShortcutUI()
	s := readOnlySession{asked: make(chan bool, 1)}
	a.client = s
	for _, want := range []bool{true, false} {
		a.submit("/ro", modeSend)
		r := nextRPCResult(t, a)
		if r.err != nil {
			t.Fatal(r.err)
		}
		if got := <-s.asked; got != want {
			t.Fatalf("/ro asked for read-only %v, want %v", got, want)
		}
		r.fn()
		if a.state.ReadOnly != want || len(a.queued) != 0 || a.task != "" {
			t.Fatalf("after /ro: read-only %v, queued %d, task %q", a.state.ReadOnly, len(a.queued), a.task)
		}
	}
}

func TestBuiltinsTableIsCompleteAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range builtins {
		if c.name == "" || c.desc == "" || c.run == nil || strings.ContainsAny(c.name, " /:") {
			t.Errorf("incomplete command %+v", c)
		}
		if seen[c.name] {
			t.Errorf("%s is listed twice", c.name)
		}
		seen[c.name] = true
		if got, ok := findCommand(c.name); !ok || got.name != c.name {
			t.Errorf("findCommand(%q) = %+v, %v", c.name, got, ok)
		}
	}
	for _, name := range []string{"model", "effort", "new", "resume", "compact", "context", "mcp", "quit"} {
		if !seen[name] {
			t.Errorf("/%s is missing", name)
		}
	}
	if _, ok := findCommand("nope"); ok {
		t.Error("an unknown name was found")
	}
}

func TestMenuHintOffersRunOnlyWhereEnterRuns(t *testing.T) {
	if got := menuHint(true); got != "tab complete · enter run · esc close" {
		t.Errorf("menuHint(true) = %q", got)
	}
	if got := menuHint(false); got != "tab complete · esc close" {
		t.Errorf("menuHint(false) = %q", got)
	}
}

func TestEnterRunsCommandsWhoseArgumentsAreOptional(t *testing.T) {
	a := &attachUI{commands: hostedCommands()}
	items := map[string]tui.Item{}
	for _, it := range a.completionItems(true) {
		items[it.Label] = it
	}
	for label, want := range map[string]bool{
		"/model":       true,  // no arguments
		"/tasks":       true,  // optional: /tasks stop <id>
		"/compact":     true,  // optional instructions
		"/btw":         false, // needs a question
		"/review":      false, // a template takes its arguments
		"/skill:issue": false,
	} {
		it, ok := items[label]
		if !ok {
			t.Fatalf("%s missing from the menu", label)
		}
		if got := enterRuns(true, it); got != want {
			t.Errorf("enterRuns(%s) = %v, want %v", label, got, want)
		}
	}
	if enterRuns(false, items["/skill:issue"]) {
		t.Error("Enter runs a skill completed mid-message")
	}
	if c, _ := findCommand("cd"); c.args != wantsArgs {
		t.Error("/cd must complete on Enter so that a path can follow")
	}
}

func TestCompletionItemsMidMessageListSkillsOnly(t *testing.T) {
	a := &attachUI{commands: hostedCommands()}
	got := a.completionItems(false)
	if len(got) != 1 || got[0].Label != "/skill:issue" || got[0].Alias != "issue" || got[0].Value != "/skill:issue" || !got[0].Args || strings.Contains(got[0].Detail, "\n") {
		t.Errorf("mid-message: %+v", got)
	}
	var first []string
	for _, it := range a.completionItems(true) {
		first = append(first, it.Label)
	}
	for _, want := range []string{"/model", "/review", "/skill:issue"} {
		if !slices.Contains(first, want) {
			t.Errorf("first word lacks %s: %v", want, first)
		}
	}
	seen := map[string]int{}
	for _, label := range first {
		seen[label]++
		if seen[label] > 1 {
			t.Errorf("%s offered twice", label)
		}
	}
}

func TestMenuHintMidMessageSkill(t *testing.T) {
	if got := menuHint(enterRuns(false, tui.Item{Args: true})); got != "tab complete · esc close" {
		t.Errorf("got %q", got)
	}
}

func TestModelTextShowsProviderOnlyForSharedIDs(t *testing.T) {
	refs := []string{"openai/gpt-6.1-sol", "chatgpt/gpt-6.1-sol", "openai/gpt-6-luna"}
	shared := sharedModelIDs(refs)
	for ref, want := range map[string]string{
		"openai/gpt-6-luna":   "Luna 6",
		"openai/gpt-6.1-sol":  "Sol 6.1 " + tui.StyleDim + "openai" + tui.StyleDimOff,
		"chatgpt/gpt-6.1-sol": "Sol 6.1 " + tui.StyleDim + "chatgpt" + tui.StyleDimOff,
	} {
		if got := modelText(ref, shared); got != want {
			t.Errorf("modelText(%q) = %q, want %q", ref, got, want)
		}
	}
	if len(sharedModelIDs([]string{"a/x", "a/y"})) != 0 {
		t.Error("one provider's models are never shared")
	}
}
