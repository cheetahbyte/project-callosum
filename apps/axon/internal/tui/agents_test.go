package tui

import (
	"strings"
	"testing"
	"time"
)

func TestFormatAge(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Second: "0s", 0: "0s", 41 * time.Second: "41s", 59 * time.Second: "59s",
		60 * time.Second: "1m", 3*time.Minute + 59*time.Second: "3m",
		time.Hour + 2*time.Minute: "1h 2m", 25 * time.Hour: "25h 0m",
	} {
		if got := FormatAge(d); got != want {
			t.Errorf("FormatAge(%v) = %q, want %q", d, got, want)
		}
	}
}

func liveAgentFixture() []AgentRow {
	return []AgentRow{
		{ID: "a", Name: "Mochi", CanDelegate: true, Model: "claude-sonnet-4-5", Activity: "Which config?", State: AgentNeedsInput, Age: 3 * time.Minute},
		{ID: "b", Name: "Fig", Model: "gpt-5.1", Activity: "Read(internal/tui/frame.go)", State: AgentWorking, Age: 41 * time.Second},
		{ID: "c", Name: "Nori", Model: "gpt-5.1", Activity: "Thinking…", State: AgentWorking},
	}
}

func TestAgentsShowModelStatusAndAge(t *testing.T) {
	a := NewAgents()
	a.Update(liveAgentFixture(), "✶")
	text := strings.Join(plainAll(a.RenderMenu(120, 10)), "\n")
	for _, want := range []string{"✻ Lead    Mochi", "claude-sonnet-4-5", "Which config?", "3m", "✶ Worker  Fig", "gpt-5.1", "Read(internal/tui/frame.go)", "41s"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if title := plain(a.PanelTitle(120)); title != "Agents · 3 running" {
		t.Errorf("title = %q", title)
	}
}

func TestAgentsRowsFitNarrowPanels(t *testing.T) {
	for w := 1; w <= 120; w++ {
		a := NewAgents()
		a.Update(liveAgentFixture(), "")
		for _, row := range a.RenderMenu(w, 10) {
			if displayWidth(row) != w {
				t.Fatalf("width %d: %q", w, plain(row))
			}
		}
	}
	a := NewAgents()
	a.Update(liveAgentFixture(), "")
	text := strings.Join(plainAll(a.RenderMenu(60, 10)), "\n")
	if !strings.Contains(text, "claude-sonnet-4-5") || !strings.Contains(text, "41s") {
		t.Fatalf("model or age lost: %s", text)
	}
}

func TestAgentsSelectionFollowsIdentityAndMovesWhenAgentEnds(t *testing.T) {
	a := NewAgents()
	rows := liveAgentFixture()
	a.Update(rows, "")
	a.Move(1)
	a.Update([]AgentRow{rows[1], rows[0], rows[2]}, "")
	if r, ok := a.Selected(); !ok || r.ID != "b" {
		t.Fatalf("selected %+v, %v", r, ok)
	}
	a.Update([]AgentRow{rows[0], rows[2]}, "")
	if r, ok := a.Selected(); !ok || r.ID != "a" {
		t.Fatalf("selected %+v, %v", r, ok)
	}
	a.Update(nil, "")
	if _, ok := a.Selected(); ok {
		t.Fatal("ended agent still selected")
	}
}

func TestAgentsScrollSelectedRowIntoView(t *testing.T) {
	a := NewAgents()
	a.Update(liveAgentFixture(), "")
	a.Move(2)
	rows := plainAll(a.RenderMenu(80, 2))
	if len(rows) != 2 || !strings.Contains(strings.Join(rows, "\n"), "❯ ✽ Worker  Nori") {
		t.Fatalf("rows = %q", rows)
	}
}

func TestAgentsEmpty(t *testing.T) {
	a := NewAgents()
	rows := plainAll(a.RenderMenu(80, 10))
	if len(rows) != 1 || !strings.Contains(rows[0], "No running subagents.") {
		t.Fatalf("rows = %q", rows)
	}
	if a.RenderMenu(80, 0) != nil {
		t.Fatal("rendered without room")
	}
}
