package tui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rivo/uniseg"
)

var sgrPattern = regexp.MustCompile("\x1b\\[[0-9;]*m|\x1b\\]8;[^\x1b]*\x1b\\\\")

func plain(s string) string { return sgrPattern.ReplaceAllString(s, "") }

func plainAll(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = plain(l)
	}
	return out
}

func render(width int, doc string) []string {
	m := NewMarkdown(width)
	return append(m.Write(doc), m.Flush()...)
}

func TestCommitsOnlyCompleteLines(t *testing.T) {
	m := NewMarkdown(80)
	if got := m.Write("Hello wor"); len(got) != 0 {
		t.Fatalf("partial line committed: %q", got)
	}
	if got := plainAll(m.Pending()); !slices.Equal(got, []string{"Hello wor"}) {
		t.Fatalf("pending = %q", got)
	}
	if got := m.Write("ld\n"); len(got) != 0 {
		t.Fatalf("paragraph committed before it ended: %q", got)
	}
	if got := plainAll(m.Pending()); !slices.Equal(got, []string{"Hello world"}) {
		t.Fatalf("pending after newline = %q", got)
	}
	if got := plainAll(m.Write("\n")); !slices.Equal(got, []string{"Hello world", ""}) {
		t.Fatalf("committed = %q", got)
	}
	if got := m.Pending(); len(got) != 0 {
		t.Fatalf("pending after blank line = %q", got)
	}
	if got := m.Flush(); len(got) != 0 {
		t.Fatalf("flush after complete line = %q", got)
	}
}

const sampleDoc = "# Heading with **bold**\n\nSome *italic* text and `code` and a [link](https://example.com).\n" +
	"- item one\n  - nested **item**\n1. first\n2. second\n> quoted _text_\n\n" +
	"```go\nfunc main() { fmt.Println(\"**x**\") }\n```\n" +
	"| a | b |\n|:--|--:|\n| 日本 | 👍🏽 |\n| long cell | [x](https://t.example/c) |\n" +
	"- item with https://example.com/a/very/long/path/that/wraps?q=1, <https://a.b/c> and [lnk](mailto:a@b.c)\n" +
	"after the table, a long paragraph that needs to wrap because it is much wider than the configured width of the renderer.\n" +
	"tail without newline"

func TestFragmentBoundariesDoNotMatter(t *testing.T) {
	whole := render(40, sampleDoc)
	m := NewMarkdown(40)
	var bytewise []string
	for i := 0; i < len(sampleDoc); i++ {
		bytewise = append(bytewise, m.Write(sampleDoc[i:i+1])...)
		m.Pending()
	}
	bytewise = append(bytewise, m.Flush()...)
	if !slices.Equal(whole, bytewise) {
		t.Fatalf("whole and bytewise differ:\nwhole:    %q\nbytewise: %q", whole, bytewise)
	}
	lines := NewMarkdown(40)
	var linewise []string
	for _, l := range strings.SplitAfter(sampleDoc, "\n") {
		linewise = append(linewise, lines.Write(l)...)
	}
	linewise = append(linewise, lines.Flush()...)
	if !slices.Equal(whole, linewise) {
		t.Fatalf("whole and linewise differ:\nwhole:    %q\nlinewise: %q", whole, linewise)
	}
	if len(whole) < 10 {
		t.Fatalf("too few lines: %q", whole)
	}
	if !strings.Contains(strings.Join(whole, ""), linkPrefix) {
		t.Fatal("sample has no hyperlink")
	}
}

func TestFencedCodeIsVerbatim(t *testing.T) {
	m := NewMarkdown(80)
	if got := plainAll(m.Write("```go\n")); !slices.Equal(got, []string{"go"}) {
		t.Fatalf("fence label = %q", got)
	}
	got := plainAll(m.Write("x := **a** _b_ `c` [d](e)\n"))
	if !slices.Equal(got, []string{"  x := **a** _b_ `c` [d](e)"}) {
		t.Fatalf("code line not committed verbatim: %q", got)
	}
	got = plainAll(m.Write("# not a heading\n- not a list\n"))
	if !slices.Equal(got, []string{"  # not a heading", "  - not a list"}) {
		t.Fatalf("markers interpreted inside fence: %q", got)
	}
	if got := m.Write("```\n"); len(got) != 0 {
		t.Fatalf("closing fence printed: %q", got)
	}
	m.Write("**bold** again\n")
	got = plainAll(m.Flush())
	if !slices.Equal(got, []string{"bold again"}) {
		t.Fatalf("fence not closed: %q", got)
	}
}

func cellColumns(line string) []int {
	var cols []int
	col := 0
	g := uniseg.NewGraphemes(line)
	for g.Next() {
		if g.Str() == "│" {
			cols = append(cols, col)
		}
		col += g.Width()
	}
	return cols
}

func TestTableIsHeldUntilComplete(t *testing.T) {
	m := NewMarkdown(80)
	table := "| name | value |\n|---|---:|\n| 日本語 | 1 |\n| a much longer name | 22 |\n"
	if got := m.Write(table); len(got) != 0 {
		t.Fatalf("table rows committed before completion: %q", got)
	}
	if len(m.Pending()) == 0 {
		t.Fatal("unfinished table is not shown as pending")
	}
	got := plainAll(m.Write("after\n"))
	if len(got) != 4 || !strings.Contains(got[3], "a much longer name") {
		t.Fatalf("table not committed on a non-table line: %q", got)
	}
	var want []int
	for _, line := range got {
		if !strings.Contains(line, "│") {
			continue
		}
		cols := cellColumns(line)
		if want == nil {
			want = cols
		} else if !slices.Equal(cols, want) {
			t.Fatalf("columns not aligned in %q: %v, want %v\n%q", line, cols, want, got)
		}
	}
	if want == nil {
		t.Fatalf("no table separators: %q", got)
	}

	m = NewMarkdown(80)
	m.Write(table)
	if got := plainAll(m.Flush()); len(got) < 4 || !strings.Contains(got[len(got)-1], "a much longer name") {
		t.Fatalf("flush did not complete the table: %q", got)
	}
}

func TestWrapsToWidth(t *testing.T) {
	para := strings.Repeat("lorem ipsum ", 17)[:200]
	got := plainAll(render(40, para+"\n"))
	if len(got) < 5 {
		t.Fatalf("expected wrapping, got %q", got)
	}
	for _, l := range got {
		if w := uniseg.StringWidth(l); w > 40 {
			t.Fatalf("line %q is %d cells wide", l, w)
		}
	}
	if joined := strings.Join(strings.Fields(strings.Join(got, " ")), " "); joined != strings.TrimSpace(para) {
		t.Fatalf("words lost in wrapping: %q", joined)
	}

	got = plainAll(render(40, "- "+para+"\n"))
	if !strings.HasPrefix(got[0], "• lorem") {
		t.Fatalf("first item line = %q", got[0])
	}
	for _, l := range got[1:] {
		if !strings.HasPrefix(l, "  ") || strings.HasPrefix(l, "   ") {
			t.Fatalf("continuation line %q is not indented under the item text", l)
		}
		if w := uniseg.StringWidth(l); w > 40 {
			t.Fatalf("line %q is %d cells wide", l, w)
		}
	}
}

func TestInlineStyles(t *testing.T) {
	got := render(80, "**bold** *it* `code` [link](https://x.y) ~~gone~~\n")
	if len(got) != 1 {
		t.Fatalf("lines = %q", got)
	}
	if p := plain(got[0]); p != "bold it code link (https://x.y) gone" {
		t.Fatalf("plain = %q", p)
	}
	for _, want := range []string{styleBold + "bold", styleItalic + "it", styleCode + "code", styleLink + "link", styleStrike + "gone"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("raw %q lacks %q", got[0], want)
		}
	}
	for _, literal := range []string{"a * b", "2 * 3 = 6", "*unclosed", "snake_case_name", "**half"} {
		if p := plainAll(render(80, literal+"\n")); !slices.Equal(p, []string{literal}) {
			t.Errorf("%q rendered as %q", literal, p)
		}
	}
}

func TestHeadingsAndLists(t *testing.T) {
	doc := "# Title\n## Sub\n- a\n- b\n  - c\n* d\n1. one\n2. two\n   3. three\n> quote\n> > deeper\n"
	got := plainAll(render(80, doc))
	want := []string{"Title", "Sub", "• a", "• b", "  • c", "• d", "1. one", "2. two", "   3. three", "│ quote", "│ │ deeper"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestEscapeSequencesAreMadeVisible(t *testing.T) {
	evil := "clear \x1b[2J bell \x07 csi \u009b31m title \x1b]0;pwned\x07 cr \r!"
	m := NewMarkdown(200)
	var raw []string
	raw = append(raw, m.Write(evil+"\n")...)
	raw = append(raw, m.Write("```\n"+evil+"\n```\n")...)
	raw = append(raw, m.Write("| "+evil+" | b |\n|---|---|\n| c | d |\n")...)
	raw = append(raw, m.Write("> "+evil)...)
	raw = append(raw, m.Pending()...)
	raw = append(raw, m.Flush()...)
	if len(raw) < 5 {
		t.Fatalf("too few lines: %q", raw)
	}
	for _, line := range raw {
		rest := plain(line)
		for _, bad := range []string{"\x1b", "\x07", "\u009b", "\r"} {
			if strings.Contains(rest, bad) {
				t.Fatalf("line %q contains raw %q", line, bad)
			}
		}
	}
	if !strings.Contains(plain(raw[0]), `\x1b[2J`) {
		t.Fatalf("escape not shown as visible text: %q", raw[0])
	}
	if s := Sanitize("a\tb\nc\x1b[0m\x00"); s != "a\tb\nc\\x1b[0m\\x00" {
		t.Fatalf("Sanitize = %q", s)
	}
}

// The renderer writes SGR sequences of its own, so the check must look at
// the raw line: a model's color sequence has to arrive as visible text.
func TestModelStyleSequencesAreMadeVisible(t *testing.T) {
	m := NewMarkdown(200)
	var raw []string
	raw = append(raw, m.Write("red \x1b[31mtext\x1b[0m and \x1b[1;4mbold\n")...)
	raw = append(raw, m.Write("**strong \x1b[7m** `code \x1b[32m`\n")...)
	raw = append(raw, m.Write("```\ninside \x1b[35mfence\n```\n")...)
	raw = append(raw, m.Write("| \x1b[33mcell | b |\n|---|---|\n| c | d |\n")...)
	raw = append(raw, m.Flush()...)
	joined := strings.Join(raw, "\n")
	for _, seq := range []string{"\x1b[31m", "\x1b[0mtext", "\x1b[1;4m", "\x1b[7m", "\x1b[32m", "\x1b[35m", "\x1b[33m"} {
		if strings.Contains(joined, seq) {
			t.Errorf("model sequence %q reached the output: %q", seq, joined)
		}
	}
	for _, visible := range []string{`\x1b[31m`, `\x1b[0m`, `\x1b[1;4m`, `\x1b[7m`, `\x1b[32m`, `\x1b[35m`, `\x1b[33m`} {
		if !strings.Contains(plain(joined), visible) {
			t.Errorf("model sequence %s is not shown as text: %q", visible, joined)
		}
	}
}

func TestWideCharacters(t *testing.T) {
	text := strings.Repeat("日本語のテキスト", 5) + strings.Repeat("👍🏽👨‍👩‍👧", 6)
	got := plainAll(render(21, text+"\n"))
	if len(got) < 4 {
		t.Fatalf("expected wrapping, got %q", got)
	}
	for _, l := range got {
		if w := uniseg.StringWidth(l); w > 21 {
			t.Fatalf("line %q is %d cells wide", l, w)
		}
	}
	if joined := strings.Join(got, ""); joined != text {
		t.Fatalf("clusters split or lost:\n%q\n%q", joined, text)
	}
}

func assertFits(t *testing.T, width int, lines []string) {
	t.Helper()
	for _, l := range lines {
		if w := displayWidth(l); w > width {
			t.Fatalf("line %q is %d cells wide, width is %d", plain(l), w, width)
		}
	}
}

func wideTable() string {
	return "| name | description |\n|---|---|\n" +
		"| alpha | " + strings.Repeat("this cell holds a long description ", 4) + "|\n" +
		"| b | short |\n" +
		"| gamma | " + strings.Repeat("another quite lengthy piece of text ", 4) + "|\n"
}

func TestWideTableFitsWidth(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, width := range []int{100, 40} {
		got := render(width, wideTable())
		assertFits(t, width, got)
		p := plainAll(got)
		if !strings.Contains(p[0], "│") || !strings.HasPrefix(p[1], "─") || !strings.Contains(p[1], "┼") {
			t.Fatalf("width %d: not a grid: %q", width, p)
		}
		for _, l := range p[2:] {
			if strings.HasPrefix(l, "┼") {
				t.Fatalf("width %d: separator split: %q", width, p)
			}
		}
		var want []int
		for _, l := range p {
			if cols := cellColumns(l); len(cols) > 0 {
				if want == nil {
					want = cols
				} else if !slices.Equal(cols, want) {
					t.Fatalf("width %d: columns not aligned in %q: %v want %v", width, l, cols, want)
				}
			}
		}
		joined := strings.Join(strings.Fields(strings.Join(p, " ")), " ")
		for _, w := range []string{"alpha", "gamma", "short", "lengthy", "description"} {
			if !strings.Contains(joined, w) {
				t.Fatalf("width %d: word %q lost: %q", width, w, p)
			}
		}
	}
}

func TestWideTableKeepsNarrowColumns(t *testing.T) {
	got := plainAll(render(40, wideTable()))
	if !strings.HasPrefix(got[0], "name  │ ") {
		t.Fatalf("narrow column was shrunk: %q", got[0])
	}
}

func TestWideTableWithCJK(t *testing.T) {
	doc := "| 名前 | 説明 |\n|---|---|\n| 日本語 | " + strings.Repeat("これは長い説明のテキストです", 6) + " |\n| 👍🏽 | " + strings.Repeat("emoji 👨‍👩‍👧 mixed ", 8) + " |\n"
	for _, width := range []int{60, 31} {
		got := render(width, doc)
		assertFits(t, width, got)
		joined := strings.Join(plainAll(got), "")
		for _, c := range []string{"日本語", "👍🏽", "👨‍👩‍👧"} {
			if !strings.Contains(joined, c) {
				t.Fatalf("width %d: cluster %q split or lost: %q", width, c, got)
			}
		}
	}
}

func TestTooNarrowTableFallsBack(t *testing.T) {
	doc := "| key | value | note |\n|---|---|---|\n| a | one | first |\n| b | two | second |\n"
	got := plainAll(render(12, doc))
	assertFits(t, 12, got)
	want := []string{"key: a", "value: one", "note: first", "", "key: b", "value: two", "note: second"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	for _, l := range got {
		if strings.ContainsAny(l, "│┼─") {
			t.Fatalf("grid characters in fallback: %q", got)
		}
	}
	long := plainAll(render(12, "| header | v |\n|---|---|\n| "+strings.Repeat("word ", 10)+"| x |\n| y | z |\n"))
	assertFits(t, 12, long)
}

func TestFittingTableUnchanged(t *testing.T) {
	doc := "| name | value |\n|:--|--:|\n| 日本 | 1 |\n| long cell | 22 |\n"
	want := []string{
		"\x1b[1mname\x1b[22m      \x1b[2m│\x1b[22m \x1b[1mvalue\x1b[22m",
		"\x1b[2m──────────┼──────\x1b[22m",
		"日本      \x1b[2m│\x1b[22m     1",
		"long cell \x1b[2m│\x1b[22m    22",
	}
	for _, width := range []int{80, 17} {
		if got := render(width, doc); !slices.Equal(got, want) {
			t.Fatalf("width %d: got  %q\nwant %q", width, got, want)
		}
	}
}

func TestWideTableStreamingMatchesWhole(t *testing.T) {
	doc := wideTable() + "after\n"
	for _, width := range []int{100, 40, 12} {
		whole := render(width, doc)
		m := NewMarkdown(width)
		var got []string
		for i := 0; i < len(doc); i += 3 {
			got = append(got, m.Write(doc[i:min(i+3, len(doc))])...)
			assertFits(t, width, m.Pending())
		}
		got = append(got, m.Flush()...)
		if !slices.Equal(whole, got) {
			t.Fatalf("width %d: fragments differ:\nwhole: %q\nfrags: %q", width, whole, got)
		}
		assertFits(t, width, whole)
	}
}

func TestPendingTableFollowsResize(t *testing.T) {
	m := NewMarkdown(100)
	m.Write(wideTable())
	assertFits(t, 100, m.Pending())
	m.SetWidth(30)
	assertFits(t, 30, m.Pending())
	got := m.Write("after\n")
	assertFits(t, 30, got)
	if !slices.Equal(got, render(30, wideTable())) {
		t.Fatalf("table committed at stale width: %q", got)
	}
}
