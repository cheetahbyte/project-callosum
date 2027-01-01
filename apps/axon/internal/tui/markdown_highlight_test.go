package tui

import (
	"slices"
	"strings"
	"testing"
)

const goFence = "```go\nfunc main() { // run\n\t/* start\n\tmiddle */ x := \"s\" + `raw\n\tmore`\n}\n```\nafter\n"

func TestFenceIsHighlighted(t *testing.T) {
	got := all(t, 80, goFence)
	want := []string{"go", "  func main() { // run", "      /* start", "      middle */ x := \"s\" + `raw", "      more`", "  }", "after"}
	if p := plainAll(got); !slices.Equal(p, want) {
		t.Fatalf("plain = %q\nwant %q", p, want)
	}
	for _, c := range []string{"\x1b[35mfunc\x1b[39m", "\x1b[2;3m// run\x1b[22;23m", "\x1b[32m\"s\"\x1b[39m"} {
		if !strings.Contains(got[1]+got[3], c) {
			t.Errorf("missing %q in %q %q", c, got[1], got[3])
		}
	}
	if !strings.Contains(got[2], "\x1b[2;3m") || !strings.Contains(got[3], "\x1b[2;3m    middle */\x1b[22;23m") {
		t.Errorf("block comment state not carried: %q %q", got[2], got[3])
	}
	if !strings.Contains(got[4], "\x1b[32m    more`") {
		t.Errorf("raw string state not carried: %q", got[4])
	}
	if strings.Contains(got[6], "\x1b[3") {
		t.Errorf("state leaked after the fence: %q", got[6])
	}
}

func TestNoHighlightWithoutLanguageOrWhenOff(t *testing.T) {
	for _, doc := range []string{"```\nfunc main() {}\n```\n", "```text\nfunc main() {}\n```\n", "```unknownlang\nfunc main() {}\n```\n"} {
		for _, l := range all(t, 80, doc) {
			if strings.Contains(l, "\x1b[3") && !strings.HasPrefix(l, styleDim) {
				t.Errorf("colored without a known language: %q", l)
			}
		}
	}
	m := NewMarkdown(80)
	m.SetHighlight(false)
	out := append(m.Write(goFence), m.Flush()...)
	for _, l := range out[1:] {
		if strings.Contains(l, "\x1b[3") || strings.Contains(l, "\x1b[2;3") {
			t.Errorf("highlight off but colored: %q", l)
		}
	}
	if got := plainAll(out); got[1] != "  func main() { // run" {
		t.Errorf("plain code changed: %q", got)
	}
}

func TestHighlightedCodeDiffAndQuoteAndPending(t *testing.T) {
	got := all(t, 80, "> ```diff\n> -old\n> +new\n> ```\n")
	if len(got) != 3 || !strings.HasSuffix(got[1], "\x1b[31m-old\x1b[39m") || !strings.HasSuffix(got[2], "\x1b[32m+new\x1b[39m") {
		t.Fatalf("diff in a quote: %q", got)
	}
	m := NewMarkdown(80)
	m.Write("```python\ndef f(): return 1")
	p := m.Pending()
	if len(p) != 1 || !strings.Contains(p[0], "\x1b[35mdef\x1b[39m") {
		t.Fatalf("pending code line not highlighted: %q", p)
	}
	m.Write("\n")
	m.Write("s = '''open\n")
	m.Write("still")
	if p = m.Pending(); len(p) != 1 || !strings.Contains(p[0], "\x1b[32mstill") {
		t.Fatalf("pending = %q", p)
	}
	if got := m.Write(" string\n"); len(got) != 1 || !strings.Contains(got[0], "\x1b[32mstill string") {
		t.Fatalf("pending call changed the carried state: %q", got)
	}
}

func TestHighlightedCodeIsSanitized(t *testing.T) {
	doc := "```go\nx := \"\x1b[2J\" // \x07 \u009b\n```\n"
	for _, l := range all(t, 80, doc) {
		for _, bad := range []string{"\x07", "\u009b", "\x1b[2J"} {
			if strings.Contains(l, bad) {
				t.Fatalf("control sequence %q reached output: %q", bad, l)
			}
		}
	}
}

func TestHighlightedLongLinesStayWhole(t *testing.T) {
	long := "x := \"" + strings.Repeat("y", 300) + "\""
	got := all(t, 40, "```go\n"+long+"\n```\n")
	if len(got) != 2 || plain(got[1]) != "  "+long {
		t.Fatalf("long highlighted line changed: %q", got)
	}
}

func TestDimKeepsRowFaintAroundOtherStyles(t *testing.T) {
	row := "a " + styleBold + "b" + styleBoldOff + " " + "\x1b[2;3mc\x1b[22;23m" + " d"
	got := Dim(row)
	want := styleDim + "a " + styleBold + "b" + styleBoldOff + styleDim + " " + "\x1b[2;3mc\x1b[22;23m" + styleDim + " d" + styleReset
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if plain(Dim("x\x1b[2Jy")) != `x\x1b[2Jy` {
		t.Fatalf("control sequence not made visible: %q", Dim("x\x1b[2Jy"))
	}
}
