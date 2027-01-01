package main

import (
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/codemode"
)

// The transcript reads what codemode.Render writes, so the cases are built
// with it: a change of the format fails here instead of showing labels.
func TestScriptResultFromRender(t *testing.T) {
	render := func(o codemode.Output) string {
		text, _, _ := codemode.Render(o, 10000)
		return text
	}
	cases := []struct {
		name       string
		out        codemode.Output
		body, wall string
	}{
		{"one item", codemode.Output{Items: []codemode.Item{{Text: "hello"}}, Wall: 40 * time.Millisecond}, "hello", "0.0s"},
		{"labels dropped", codemode.Output{Items: []codemode.Item{{Text: "a"}, {Text: "b\nc"}}, Wall: 1500 * time.Millisecond}, "a\nb\nc", "1.5s"},
		{"console only", codemode.Output{Console: []string{"x", "y"}}, "x\ny", "0.0s"},
		{"nothing", codemode.Output{}, "", "0.0s"},
		{"error", codemode.Output{Items: []codemode.Item{{Text: "partial"}}, Err: "boom", Kind: "script", Wall: 12 * time.Second}, "partial\nScript error (script):\nboom", "12s"},
	}
	for _, c := range cases {
		body, wall, ok := scriptResult(render(c.out))
		if !ok || body != c.body || wall != c.wall {
			t.Errorf("%s: got %q %q %v, want %q %q", c.name, body, wall, ok, c.body, c.wall)
		}
	}
	if _, _, ok := scriptResult("Tool codemode not found"); ok {
		t.Error("other text read as a script result")
	}
}

func TestScriptCallView(t *testing.T) {
	text, _, _ := codemode.Render(codemode.Output{Items: []codemode.Item{{Text: "a"}, {Text: "b"}}, Wall: 1200 * time.Millisecond}, 10000)
	if suffix, rows := callView("codemode", nil, callResult{text: text}, 5*time.Second); suffix != "· 1.2s · 2 lines" || rows != nil {
		t.Errorf("script: %q %q", suffix, rows)
	}
	if got := resultText("codemode", text); got != "a\nb" {
		t.Errorf("panel text %q", got)
	}
	if got := resultText("bash", text); got != text {
		t.Errorf("bash text changed: %q", got)
	}
}
