package main

import (
	"testing"
	"time"
)

func TestScriptResultText(t *testing.T) {
	const head = "Script completed\nWall time 0.0 seconds\nOutput:\n"
	cases := []struct {
		name, text, body, wall string
	}{
		{"one item", head + "hello", "hello", "0.0s"},
		{"labels dropped", "Script completed\nWall time 1.5 seconds\nOutput:\n==> text 1/2 <==\na\n==> text 2/2 <==\nb\nc", "a\nb\nc", "1.5s"},
		{"console only", head + "(none)\n<console_output>\nx\ny\n</console_output>", "x\ny", "0.0s"},
		{"nothing", head + "(none)", "", "0.0s"},
		{"error", "Script failed\nWall time 12.0 seconds\nOutput:\npartial\nScript error (script):\nboom", "partial\nScript error (script):\nboom", "12s"},
	}
	for _, c := range cases {
		body, wall, ok := scriptResult(c.text)
		if !ok || body != c.body || wall != c.wall {
			t.Errorf("%s: got %q %q %v, want %q %q", c.name, body, wall, ok, c.body, c.wall)
		}
	}
	if _, _, ok := scriptResult("Tool codemode not found"); ok {
		t.Error("other text read as a script result")
	}
}

func TestScriptCallView(t *testing.T) {
	const text = "Script completed\nWall time 1.2 seconds\nOutput:\n==> text 1/2 <==\na\n==> text 2/2 <==\nb"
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
