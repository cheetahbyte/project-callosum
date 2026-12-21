package terminal

import (
	"strings"
	"testing"
)

func TestLiveFrameBoxesComposerAndKeepsCursorOnInput(t *testing.T) {
	var out, diag strings.Builder
	s := &screen{out: &out, err: &diag, live: true, width: func() int { return 32 }}
	s.draw(nil, "ready", func(_ int) (string, int) { return "draft", 3 })
	got := diag.String()
	for _, want := range []string{"╭", "╮", "│ ready > draft", "╰", "╯", "\x1b[1A"} {
		if !strings.Contains(got, want) {
			t.Errorf("frame missing %q in %q", want, got)
		}
	}
}
