package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/axon/internal/tui"
)

func newThemeTestUI(t *testing.T, mode string) *attachUI {
	t.Helper()
	t.Setenv("AXON_HOME", t.TempDir())
	t.Setenv("COLORTERM", "")
	u := &attachUI{
		term:   new(tui.Terminal),
		screen: tui.NewScreen(nil),
		editor: tui.NewEditor(nil),
		md:     tui.NewMarkdown(80),
		width:  80,
	}
	u.setTheme(mode)
	u.outcome = tui.Status{State: "done"}
	return u
}

func TestInteractiveAutoThemeNotifications(t *testing.T) {
	u := newThemeTestUI(t, "auto")
	for _, step := range []struct {
		name, input string
		light       bool
	}{
		{"OSC baseline", "\x1b]11;rgb:f/f/f\x07", true},
		{"notification matches baseline", "\x1b[?997;2n", true},
		{"matching notification still takes precedence", "\x1b]11;rgb:0/0/0\x07", true},
		{"live light to dark", "\x1b[?997;1n", false},
		{"delayed OSC is stale", "\x1b]11;rgb:f/f/f\x07", false},
		{"duplicate dark", "\x1b[?997;1n", false},
		{"live dark to light", "\x1b[?997;2n", true},
	} {
		for k := range tui.ReadKeys(strings.NewReader(step.input)) {
			u.key(k)
		}
		if u.light != step.light || u.shade != tui.Shade(step.light) {
			t.Errorf("%s: light=%v, shade=%q; want light=%v, shade=%q", step.name, u.light, u.shade, step.light, tui.Shade(step.light))
		}
		if u.editor.Text() != "" || u.outcome.State != "done" {
			t.Errorf("%s: report acted like typed input", step.name)
		}
	}
}

func TestInteractiveForcedThemeIgnoresTerminalReports(t *testing.T) {
	for _, mode := range []string{"light", "dark"} {
		t.Run(mode, func(t *testing.T) {
			u := newThemeTestUI(t, mode)
			input := "\x1b[?997;1n\x1b[?997;2n\x1b]11;rgb:0/0/0\x07\x1b]11;rgb:f/f/f\x07"
			for k := range tui.ReadKeys(strings.NewReader(input)) {
				u.key(k)
				if u.shade != tui.Shade(mode == "light") || u.outcome.State != "done" || u.editor.Text() != "" {
					t.Fatalf("forced %s theme reacted to terminal report %+v", mode, k)
				}
			}
		})
	}
}
