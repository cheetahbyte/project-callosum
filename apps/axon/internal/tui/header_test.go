package tui

import (
	"strings"
	"testing"
)

func TestStartHeader(t *testing.T) {
	got := plainAll(StartHeader(60, "v1.2", false))
	if len(got) != logoHeight+1 {
		t.Fatalf("got %d rows: %q", len(got), got)
	}
	for _, r := range got[:logoHeight] {
		if displayWidth(r) != (60-logoWidth)/2+logoWidth {
			t.Errorf("logo row not centered: %q", r)
		}
	}
	if v := got[logoHeight]; strings.TrimSpace(v) != "v1.2" || displayWidth(v) != (60-4)/2+4 {
		t.Errorf("version line: %q", v)
	}
}

func TestStartHeaderNarrow(t *testing.T) {
	got := plainAll(StartHeader(minLogoWidth-1, "v1.2", false))
	if len(got) != 1 || got[0] != "axon v1.2" {
		t.Errorf("got %q", got)
	}
	if got := plainAll(StartHeader(minLogoWidth, "v1.2", false)); len(got) != logoHeight+1 {
		t.Errorf("a terminal as wide as the logo shows it: %q", got)
	}
	if got := plainAll(StartHeader(6, "v1.2", false)); displayWidth(got[0]) > 5 {
		t.Errorf("version line too wide: %q", got)
	}
}
