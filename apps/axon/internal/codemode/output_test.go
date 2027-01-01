package codemode

import (
	"strings"
	"testing"
	"time"
)

func TestRender(t *testing.T) {
	text, full, cut := Render(Output{Items: []Item{{Text: "one"}}, Wall: 1200 * time.Millisecond}, 10000)
	if want := "Script completed\nWall time 1.2 seconds\nOutput:\none"; text != want || full != want || cut {
		t.Errorf("one item: %q", text)
	}

	text, _, _ = Render(Output{Items: []Item{{Text: "a"}, {Text: "b"}}}, 10000)
	if !strings.Contains(text, "==> text 1/2 <==\na\n==> text 2/2 <==\nb") {
		t.Errorf("two items: %q", text)
	}

	text, _, _ = Render(Output{}, 10000)
	if !strings.Contains(text, "Output:\n(none)") {
		t.Errorf("none: %q", text)
	}

	text, _, _ = Render(Output{Items: []Item{{Text: "x"}}, Console: []string{"l1", "l2"}}, 10000)
	if !strings.HasSuffix(text, "\n<console_output>\nl1\nl2\n</console_output>") {
		t.Errorf("console: %q", text)
	}

	text, _, _ = Render(Output{Items: []Item{{Text: "x"}}, Err: "boom (line 3)", Kind: "script"}, 10000)
	lines := strings.Split(text, "\n")
	if lines[0] != "Script failed" || lines[len(lines)-2] != "Script error (script):" || lines[len(lines)-1] != "boom (line 3)" {
		t.Errorf("failure: %q", text)
	}

	big := strings.Repeat("a", 25000) + strings.Repeat("z", 25000)
	text, full, cut = Render(Output{Items: []Item{{Text: big}}}, 1000)
	if !cut || !strings.Contains(text, "[... 46000 characters cut ...]") || len(text) > 4000+200 {
		t.Errorf("cut: cut=%v len=%d", cut, len(text))
	}
	if !strings.Contains(text, strings.Repeat("a", 2000)+"\n[") || !strings.Contains(text, "]\n"+strings.Repeat("z", 2000)) || strings.Contains(text, strings.Repeat("a", 2001)) || strings.Contains(text, strings.Repeat("z", 2001)) {
		t.Errorf("start and end not kept")
	}
	if !strings.Contains(full, big) {
		t.Errorf("full lacks the output")
	}
}
