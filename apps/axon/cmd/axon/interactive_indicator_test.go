package main

import (
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tui"
)

func TestSpinnerGlyphsAreSingleWidthAndCycle(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 2*len(spinnerGlyphs); i++ {
		g := spinnerGlyph(time.Duration(i) * tickInterval)
		if tui.TextWidth(g) != 1 {
			t.Errorf("glyph %q is %d cells wide", g, tui.TextWidth(g))
		}
		seen[g] = true
	}
	if len(seen) != len(spinnerGlyphs) || spinnerGlyph(0) == spinnerGlyph(tickInterval) {
		t.Errorf("the glyph changes every tick and cycles through %d glyphs, saw %d", len(spinnerGlyphs), len(seen))
	}
}

func TestIndicatorRowText(t *testing.T) {
	for _, c := range []struct {
		elapsed time.Duration
		output  int
		hint    string
		want    string
	}{
		{12 * time.Second, 1200, "esc to interrupt", "✻ Thinking… (12s · ↓ 1.2k tokens · esc to interrupt)"},
		{12 * time.Second, 0, "esc to interrupt", "✻ Thinking… (12s · esc to interrupt)"},
		{83 * time.Second, 40, "esc to interrupt", "✻ Thinking… (1m 23s · ↓ 40 tokens · esc to interrupt)"},
		{-1, 0, "esc to skip", "✻ Thinking… (esc to skip)"},
	} {
		if got := plain([]string{indicatorRow("✻", "Thinking…", c.elapsed, c.output, c.hint, 80)})[0]; got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	row := indicatorRow("✻", "Thinking…", time.Second, 5, "esc to interrupt", 80)
	if !strings.HasPrefix(row, tui.StyleAccent+"✻ Thinking…") || !strings.Contains(row, tui.StyleDim+" (1s") {
		t.Errorf("the glyph and verb are in the accent color, the rest dim: %q", row)
	}
}

func TestIndicatorRowGivesUpPartsToFit(t *testing.T) {
	full := "✻ Thinking… (12s · ↓ 1.2k tokens · esc to interrupt)"
	for _, c := range []struct {
		width int
		want  string
	}{
		{tui.TextWidth(full), full},
		{tui.TextWidth(full) - 1, "✻ Thinking… (12s · esc to interrupt)"},
		{tui.TextWidth("✻ Thinking… (12s · esc to interrupt)") - 1, "✻ Thinking… (esc to interrupt)"},
		{tui.TextWidth("✻ Thinking… (esc to interrupt)") - 1, "✻ Thinking…"},
		{5, "✻ Thi…"},
	} {
		got := plain([]string{indicatorRow("✻", "Thinking…", 12*time.Second, 1200, "esc to interrupt", c.width)})[0]
		if c.width == 5 {
			if tui.TextWidth(got) > 5 {
				t.Errorf("width 5: %q", got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("width %d: got %q, want %q", c.width, got, c.want)
		}
	}
	for w := 1; w <= 200; w++ {
		for _, verb := range []string{"Thinking…", "Running github:create_issue…", "Waiting for MCP servers…", "日本語を実行中…"} {
			if got := tui.TextWidth(indicatorRow("✻", verb, 83*time.Second, 12345, "esc to interrupt", w)); got > w {
				t.Fatalf("width %d verb %q: row of %d cells", w, verb, got)
			}
		}
	}
}

func TestWorkVerbFollowsTheState(t *testing.T) {
	now := time.Now()
	u := &attachUI{width: 80, running: true}
	check := func(want string) {
		t.Helper()
		if got := u.workVerb(now); got != want {
			t.Errorf("verb %q, want %q", got, want)
		}
	}
	check("Thinking…")
	u.mdStarted = true
	check("Writing…")
	u.tools = []*toolBlock{{call: &core.Block{Name: "bash"}}}
	check("Running Bash…")
	u.tools = append(u.tools, &toolBlock{call: &core.Block{Name: "read"}}, &toolBlock{call: &core.Block{Name: "ls"}})
	check("Running 3 tools…")
	u.retryAt = now.Add(1500 * time.Millisecond)
	check("Retrying in 2s…")
	u.retryAt = now.Add(-time.Second)
	check("Running 3 tools…")
	u.compacting = true
	check("Compacting…")
}

func TestIndicatorShownOnlyWhileSomethingRuns(t *testing.T) {
	u := &attachUI{width: 100, screen: tui.NewScreen(nil), runStart: time.Now().Add(-12 * time.Second), outputToks: 1200}
	if u.indicator(time.Now()) != "" {
		t.Error("idle: no indicator")
	}
	u.running = true
	if got := plain([]string{u.indicator(time.Now())})[0]; !strings.Contains(got, " Thinking… (12s · ↓ 1.2k tokens · esc to interrupt)") {
		t.Errorf("running: %q", got)
	}
}

func TestTickerExistsOnlyWhileARunIsActive(t *testing.T) {
	u := &attachUI{}
	if u.tick != nil || u.ticker != nil {
		t.Fatal("a new ui has no ticker")
	}
	u.startTick()
	if u.tick == nil || u.ticker == nil {
		t.Fatal("startTick starts the ticker")
	}
	first := u.ticker
	u.startTick()
	if u.ticker == first {
		t.Error("a second start replaces the ticker instead of adding one")
	}
	u.stopTick()
	if u.tick != nil || u.ticker != nil {
		t.Error("stopTick leaves no timer and a nil channel")
	}
	u.stopTick()
}

func TestRunTrackCountsOutputTokensOfCompletedReplies(t *testing.T) {
	tr := &runTrack{}
	tr.observe(core.Event{Kind: core.EvAssistant, Message: &core.Message{Usage: &core.Usage{Output: 30}}})
	tr.observe(core.Event{Kind: core.EvAssistant, Message: &core.Message{}})
	tr.observe(core.Event{Kind: core.EvAssistant, Message: &core.Message{Usage: &core.Usage{Output: 12}}})
	if tr.output != 42 {
		t.Errorf("output %d, want 42", tr.output)
	}
}
