package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestHostedSlashCompletesModel(t *testing.T) {
	a := attachUI{term: &tui.Terminal{}, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80}
	for _, r := range "/mod" {
		a.key(tui.Key{Rune: r})
	}
	a.key(tui.Key{Name: "tab"})
	if got := a.editor.Text(); got != "/model" {
		t.Fatalf("Tab after /mod: got %q, want /model", got)
	}
}

func TestHostedEnterCompletesSessionSkillInsideMessage(t *testing.T) {
	a := attachUI{term: &tui.Terminal{}, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80,
		commands: []terminalapi.SlashCommand{{Name: "audit", Kind: "template", Args: "complete"}, {Name: "skill:audit", Kind: "skill", Args: "complete"}}}
	for _, r := range "use /aud" {
		a.key(tui.Key{Rune: r})
	}
	a.key(tui.Key{Name: "enter"})
	if got := a.editor.Text(); got != "use /skill:audit " {
		t.Fatalf("unexpected completion: %q", got)
	}
}

func TestHostedStatusShowsContextUsage(t *testing.T) {
	a := attachUI{segments: []string{"cwd", "context"}, state: terminalapi.StateResult{Cwd: "/repo", Model: "demo/m", ContextTokens: 20000},
		modelDetails: map[string]terminalapi.ModelDetail{"demo/m": {Window: 80000}}}
	if got := a.statusLine(120); !strings.Contains(got, "20k tokens · 25% of 80k") {
		t.Fatalf("status: %q", got)
	}
}

func TestHostedStatusShortensHome(t *testing.T) {
	t.Setenv("HOME", "/Users/example")
	a := attachUI{segments: []string{"cwd", "git"}, state: terminalapi.StateResult{Cwd: "/Users/example/Developer/axon"}}
	if got := a.statusLine(120); !strings.Contains(got, "~/Developer/axon") {
		t.Fatalf("status: %q", got)
	}
}

func TestHostedDefaultStatusLinksBranchPRAndShowsChanges(t *testing.T) {
	a := attachUI{segments: statusSegments(nil), state: terminalapi.StateResult{Cwd: "/repo"}}
	a.git = "feature-x"
	a.gitChanges = "+3 ~2 ?1"
	a.pr.Number = 81
	a.pr.URL = "https://github.com/example/repo/pull/81"
	got := regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(a.statusLine(120), "")
	for _, want := range []string{"/repo · feature-x", a.pr.URL, "#81", "+3 ~2 ?1"} {
		if !strings.Contains(got, want) {
			t.Errorf("status %q missing %q", got, want)
		}
	}
}

func TestHostedSlashCompletesResume(t *testing.T) {
	a := attachUI{term: &tui.Terminal{}, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80, commands: hostBuiltins()}
	for _, r := range "/resu" {
		a.key(tui.Key{Rune: r})
	}
	a.key(tui.Key{Name: "tab"})
	if got := a.editor.Text(); got != "/resume" {
		t.Fatalf("Tab after /resu: got %q, want /resume", got)
	}
}
