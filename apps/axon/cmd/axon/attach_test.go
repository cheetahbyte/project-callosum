package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/rpc"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestAttachRemoteHint(t *testing.T) {
	a := attachUI{label: "fix-bug"}
	for _, tc := range []struct {
		width int
		want  string
	}{
		{80, tui.StyleDim + "Run on: " + tui.StyleDimOff + tui.StyleWarn + "Remote (fix-bug)" + tui.StyleFgOff},
		{18, tui.StyleWarn + "Remote (fix-bug)" + tui.StyleFgOff},
		{8, tui.StyleWarn + "Remote" + tui.StyleFgOff},
	} {
		if got := a.remoteHint(tc.width); got != tc.want {
			t.Errorf("width %d: hint = %q, want %q", tc.width, got, tc.want)
		}
	}
	a.label = ""
	if got := a.remoteHint(80); !strings.Contains(got, tui.StyleWarn+"Remote"+tui.StyleFgOff) {
		t.Errorf("unnamed hint = %q", got)
	}
	a.label = "very-long-sandbox-name"
	for w := 1; w <= 60; w++ {
		if got := a.remoteHint(w); tui.TextWidth(got) > w {
			t.Errorf("width %d: hint %q has display width %d", w, got, tui.TextWidth(got))
		}
	}
}

func TestAttachLabel(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want string
	}{
		{[]string{"ssh", "devbox", "axon", "rpc"}, "devbox"},
		{[]string{"ssh", "-T", "-p", "2222", "user@host", "axon", "rpc"}, "user@host"},
		{[]string{"/usr/local/bin/axon", "rpc"}, "axon"},
		{[]string{"glia", "rpc", "task-1"}, "glia"},
	} {
		if got := attachLabel(tc.argv); got != tc.want {
			t.Errorf("attachLabel(%v) = %q, want %q", tc.argv, got, tc.want)
		}
	}
}

func TestHostedSlashCompletesModel(t *testing.T) {
	a := attachUI{term: &tui.Terminal{}, localHost: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80}
	for _, r := range "/mod" {
		a.key(tui.Key{Rune: r})
	}
	a.key(tui.Key{Name: "tab"})
	if got := a.editor.Text(); got != "/model" {
		t.Fatalf("Tab after /mod: got %q, want /model", got)
	}
}

func TestHostedEnterCompletesSessionSkillInsideMessage(t *testing.T) {
	a := attachUI{term: &tui.Terminal{}, localHost: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80,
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
	a := attachUI{localHost: true, segments: []string{"cwd", "context"}, state: terminalapi.StateResult{Cwd: "/repo", ContextTokens: 20000, ContextWindow: 80000}}
	if got := a.statusLine(120); !strings.Contains(got, "20k tokens · 25% of 80k") {
		t.Fatalf("status: %q", got)
	}
}

func TestHostedStatusShortensHome(t *testing.T) {
	t.Setenv("HOME", "/Users/example")
	a := attachUI{localHost: true, segments: []string{"cwd", "git"}, state: terminalapi.StateResult{Cwd: "/Users/example/Developer/axon"}}
	if got := a.statusLine(120); !strings.Contains(got, "~/Developer/axon") {
		t.Fatalf("status: %q", got)
	}
}

func TestHostedDefaultStatusLinksBranchPRAndShowsChanges(t *testing.T) {
	a := attachUI{localHost: true, segments: statusSegments(nil), state: terminalapi.StateResult{Cwd: "/repo"}}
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

func TestLocalHostCompletesResume(t *testing.T) {
	a := attachUI{term: &tui.Terminal{}, localHost: true, editor: tui.NewEditor(nil), screen: tui.NewScreen(nil), md: tui.NewMarkdown(80), width: 80, commands: rpc.BuiltinCommands()}
	for _, r := range "/resu" {
		a.key(tui.Key{Rune: r})
	}
	a.key(tui.Key{Name: "tab"})
	if got := a.editor.Text(); got != "/resume" {
		t.Fatalf("Tab after /resu: got %q, want /resume", got)
	}
}
