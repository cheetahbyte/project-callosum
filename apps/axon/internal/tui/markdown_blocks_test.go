package tui

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func feedChunks(width int, chunks []string) []string {
	m := NewMarkdown(width)
	var out []string
	for _, c := range chunks {
		out = append(out, m.Write(c)...)
		m.Pending()
	}
	return append(out, m.Flush()...)
}

func byLines(doc string) []string {
	var chunks []string
	for len(doc) > 0 {
		i := strings.IndexByte(doc, '\n') + 1
		if i == 0 {
			i = len(doc)
		}
		chunks = append(chunks, doc[:i])
		doc = doc[i:]
	}
	return chunks
}

func byBytes(doc string) []string {
	chunks := make([]string, len(doc))
	for i := 0; i < len(doc); i++ {
		chunks[i] = doc[i : i+1]
	}
	return chunks
}

// all renders doc in the three feeding modes, requires identical committed
// output, and returns it.
func all(t *testing.T, width int, doc string) []string {
	t.Helper()
	whole := feedChunks(width, []string{doc})
	if got := feedChunks(width, byLines(doc)); !slices.Equal(whole, got) {
		t.Fatalf("line by line differs for %q:\nwhole: %q\nlines: %q", doc, whole, got)
	}
	if got := feedChunks(width, byBytes(doc)); !slices.Equal(whole, got) {
		t.Fatalf("byte by byte differs for %q:\nwhole: %q\nbytes: %q", doc, whole, got)
	}
	return whole
}

func expect(t *testing.T, width int, doc string, want ...string) {
	t.Helper()
	got := all(t, width, doc)
	if p := plainAll(got); !slices.Equal(p, want) {
		t.Errorf("doc %q:\ngot  %q\nwant %q", doc, p, want)
	}
}

func TestEmphasisAcrossLineBreaks(t *testing.T) {
	doc := "**bold text that spans\na line break** and *italic across\nlines*\n"
	got := all(t, 80, doc)
	if len(got) != 1 {
		t.Fatalf("lines = %q", got)
	}
	if p := plain(got[0]); p != "bold text that spans a line break and italic across lines" {
		t.Fatalf("plain = %q", p)
	}
	for _, want := range []string{styleBold + "bold text that spans a line break" + styleBoldOff, styleItalic + "italic across lines" + styleItalicOff} {
		if !strings.Contains(got[0], want) {
			t.Errorf("raw %q lacks %q", got[0], want)
		}
	}
	got = all(t, 20, doc)
	assertFits(t, 20, got)
	if !strings.Contains(strings.Join(got, "\n"), styleBold) {
		t.Fatalf("bold lost when wrapped: %q", got)
	}
}

func TestLiteralAsterisksAndUnderscores(t *testing.T) {
	for _, c := range []struct{ doc, want string }{
		{"*args", "*args"},
		{"2 * 3 = 6", "2 * 3 = 6"},
		{"*.go", "*.go"},
		{"snake_case_name", "snake_case_name"},
		{"**", "**"},
		{"an unmatched ** here", "an unmatched ** here"},
		{"*args and\nmore text", "*args and more text"},
		{"match *.go and\nthen *.rs files", "match *.go and then *.rs files"},
		{"a * b\n* c", "a * b"},
		{"my_var_name and _private", "my_var_name and _private"},
		{"~ home ~/dir", "~ home ~/dir"},
	} {
		got := all(t, 80, c.doc+"\n")
		if p := plainAll(got); len(p) == 0 || p[0] != c.want {
			t.Errorf("%q rendered as %q, want first line %q", c.doc, p, c.want)
		}
		if strings.Contains(strings.Join(got, ""), styleItalic) || strings.Contains(strings.Join(got, ""), styleBold) {
			if !strings.HasPrefix(c.doc, "__init__") {
				t.Errorf("%q was styled: %q", c.doc, got)
			}
		}
	}
}

func TestPendingParagraphSnapshots(t *testing.T) {
	m := NewMarkdown(80)
	if got := m.Write("**bold text\nstill going"); len(got) != 0 {
		t.Fatalf("paragraph committed early: %q", got)
	}
	p := m.Pending()
	if len(p) != 1 || plain(p[0]) != "**bold text still going" || strings.Contains(p[0], styleBold) {
		t.Fatalf("pending with unclosed opener = %q", p)
	}
	m.Write(" end**")
	p = m.Pending()
	if len(p) != 1 || plain(p[0]) != "bold text still going end" || !strings.Contains(p[0], styleBold) {
		t.Fatalf("pending with closed opener = %q", p)
	}
	if got := m.Write("\n"); len(got) != 0 {
		t.Fatalf("newline committed the paragraph: %q", got)
	}
	got := m.Write("\n")
	if len(got) != 2 || plain(got[0]) != "bold text still going end" || got[1] != "" {
		t.Fatalf("blank line committed %q", got)
	}
	if p := m.Pending(); len(p) != 0 {
		t.Fatalf("pending after commit = %q", p)
	}
	m.Write("next - ")
	if p := plainAll(m.Pending()); !slices.Equal(p, []string{"next -"}) {
		t.Fatalf("pending = %q", p)
	}
}

func TestPendingDoesNotChangeState(t *testing.T) {
	doc := "para one\n- item\n  - sub\n\n```go\nx := 1\n```\n> quote\n"
	a := all(t, 30, doc)
	m := NewMarkdown(30)
	var b []string
	for i := 0; i < len(doc); i++ {
		b = append(b, m.Write(doc[i:i+1])...)
		m.Pending()
		m.Pending()
	}
	b = append(b, m.Flush()...)
	if !slices.Equal(a, b) {
		t.Fatalf("pending changed output:\n%q\n%q", a, b)
	}
}

func TestSoftAndHardBreaks(t *testing.T) {
	expect(t, 80, "one\ntwo\nthree\n", "one two three")
	expect(t, 80, "one  \ntwo\\\nthree\n", "one", "two", "three")
	expect(t, 80, "**bold  \nacross**\n", "bold", "across")
	got := all(t, 80, "**bold  \nacross**\n")
	if !strings.HasPrefix(got[1], styleBold) {
		t.Fatalf("style not carried over a hard break: %q", got)
	}
	expect(t, 80, "a\n\nb\n", "a", "", "b")
	expect(t, 80, "a\n\n\n\nb\n", "a", "", "b")
}

func TestHeadingLevels(t *testing.T) {
	doc := "# one\n## two\n### three\n#### four\n##### five\n###### six\n####### seven\n#nospace\n"
	got := all(t, 80, doc)
	p := plainAll(got)
	want := []string{"one", "two", "three", "four", "five", "six", "####### seven #nospace"}
	if !slices.Equal(p, want) {
		t.Fatalf("got %q want %q", p, want)
	}
	seen := map[string]bool{}
	for _, l := range got[:6] {
		head := l[:strings.IndexByte(l, 'm')+1]
		if seen[head] {
			t.Errorf("heading style %q used twice", head)
		}
		seen[head] = true
	}
	expect(t, 80, "# Title #\n## Closed ##   \n", "Title", "Closed")
}

func TestSetextHeadings(t *testing.T) {
	expect(t, 80, "Title\n=====\ntext\n", "Title", "text")
	expect(t, 80, "Two line\ntitle\n-----\n", "Two line title")
	expect(t, 10, "---\n", "──────────")
	got := all(t, 80, "Title\n=====\n")
	if !strings.Contains(got[0], styleHeading) && !strings.Contains(got[0], "\x1b[1") {
		t.Fatalf("setext heading not styled: %q", got)
	}
	expect(t, 80, "- item\n---\n", "• item", strings.Repeat("─", 80))
}

func TestHorizontalRules(t *testing.T) {
	line := strings.Repeat("─", 20)
	expect(t, 20, "a\n\n---\n\n***\n___\n- - -\n", "a", "", line, "", line, line, line)
	expect(t, 20, "**bold**\n", "bold")
}

func TestNestedLists(t *testing.T) {
	expect(t, 80, "- a\n    - b\n        - c\n- d\n", "• a", "  • b", "    • c", "• d")
	expect(t, 80, "1. one\n   - sub\n   - sub2\n2. two\n", "1. one", "   • sub", "   • sub2", "2. two")
	expect(t, 80, "1. one\n  - lenient\n", "1. one", "   • lenient")
	expect(t, 80, "- a\n  continues here\n  and here\n- b\n", "• a continues here and here", "• b")
	expect(t, 20, "- aaaa bbbb cccc dddd eeee\n  ffff\n", "• aaaa bbbb cccc", "  dddd eeee ffff")
	expect(t, 80, "- a\n\n  para in a\n\n- b\n", "• a", "", "  para in a", "", "• b")
	expect(t, 80, "- [ ] todo\n- [x] done\n- [X] Done\n* plain [ ] x\n", "☐ todo", "☑ done", "☑ Done", "• plain [ ] x")
	expect(t, 80, "10. ten\n11. eleven\n", "10. ten", "11. eleven")
	expect(t, 80, "- a\n- **b\n  c**\n", "• a", "• b c")
	expect(t, 80, "text\n- item\n", "text", "• item")
	expect(t, 80, "- a\n  ```sh\n  ls\n  ```\n- b\n", "• a", "  sh", "    ls", "• b")
}

func TestBlockQuotes(t *testing.T) {
	expect(t, 80, "> a\n> b\n", "│ a b")
	expect(t, 80, "> quote\n> > deeper\n", "│ quote", "│ │ deeper")
	expect(t, 80, "> - a\n> - b\n", "│ • a", "│ • b")
	expect(t, 80, "> a\nlazy\n", "│ a lazy")
	expect(t, 80, "> ```go\n> x := 1\n> ```\nafter\n", "│ go", "│   x := 1", "after")
	expect(t, 80, "> a\n>\n> b\n", "│ a", "│", "│ b")
	expect(t, 80, "> a\n\nb\n", "│ a", "", "b")
	expect(t, 12, "> aaaa bbbb cccc dddd\n", "│ aaaa bbbb", "│ cccc dddd")
}

func TestCodeBlocks(t *testing.T) {
	expect(t, 80, "```go\nx := 1\n\n\ty := 2\n```\nafter\n", "go", "  x := 1", "", "      y := 2", "after")
	expect(t, 80, "```\nplain\n```\n", "  plain")
	expect(t, 80, "~~~python title=x\nprint(1)\n~~~\n", "python title=x", "  print(1)")
	expect(t, 80, "````md\n```\ninner\n```\n````\nout\n", "md", "  ```", "  inner", "  ```", "out")
	expect(t, 80, "```\nunclosed **x**\n", "  unclosed **x**")
	expect(t, 80, "  ```\n  indented\n    more\n  ```\n", "  indented", "    more")
	expect(t, 80, "text\n```\ncode\n```\nmore\n", "text", "  code", "more")
	expect(t, 80, "para\n\n    code line\n      more\n\n    again\n\nafter\n", "para", "", "  code line", "    more", "", "  again", "", "after")
	long := strings.Repeat("x", 200)
	got := plainAll(all(t, 40, "```\n"+long+"\n```\n"))
	if !slices.Equal(got, []string{"  " + long}) {
		t.Fatalf("long code line was changed: %q", got)
	}
	expect(t, 80, "```go\n**a** `b` # c\n- d\n```\n", "go", "  **a** `b` # c", "  - d")
}

func TestInlineConstructs(t *testing.T) {
	expect(t, 80, "`` a`b `` and ` x `\n", "a`b and x")
	expect(t, 80, "[text](https://x.y \"Title\") and [same](same)\n", "text (https://x.y) and same")
	expect(t, 80, "[https://x.y](https://x.y)\n", "https://x.y")
	expect(t, 80, "<https://x.y/a> and <not html>\n", "https://x.y/a and <not html>")
	expect(t, 80, "![alt text](pic.png) and ![](p.png)\n", "[image: alt text] and [image]")
	expect(t, 80, "~~gone~~ and ~one~\n", "gone and ~one~")
	expect(t, 80, "\\*not\\* \\# \\\\ \\a\n", "*not* # \\ \\a")
	expect(t, 80, "see https://example.com/a_b_c, then (https://x.y).\n", "see https://example.com/a_b_c, then (https://x.y).")
	expect(t, 80, "&amp; &lt;b&gt; &quot;x&quot; &#65;&#x42; &bogus; &amp\n", "& <b> \"x\" AB &bogus; &amp")
	expect(t, 80, "&nbsp;x\n", "\u00a0x")
	expect(t, 80, "<div class=\"x\">hi</div> **b**\n", "<div class=\"x\">hi</div> b")
	expect(t, 80, "***both***\n", "both")
	expect(t, 80, "[a **b** c](u)\n", "a b c (u)")
	expect(t, 80, "[multi\nline](u)\n", "multi line (u)")
	expect(t, 80, "`code\nspans` across\n", "code spans across")
	got := all(t, 80, "&#27;[2J &#0; &#x9b; &#1114112;\n")
	if strings.Contains(strings.Join(got, ""), "\x1b[2J") || strings.ContainsAny(strings.Join(got, ""), "\x00\u009b") {
		t.Fatalf("entity produced a control character: %q", got)
	}
}

func TestLinkStyles(t *testing.T) {
	got := all(t, 80, "[text](https://x.y)\n")
	want := linkOpen("https://x.y") + styleLink + "text" + styleLinkOff + " " + styleDim + "(https://x.y)" + styleDimOff + linkClose
	if got[0] != want {
		t.Fatalf("got %q want %q", got[0], want)
	}
}

func TestTablesStillRenderAmongBlocks(t *testing.T) {
	doc := "intro text\n| a | b |\n|---|---|\n| 1 | 2 |\nafter\n"
	got := plainAll(all(t, 80, doc))
	if len(got) != 5 || got[0] != "intro text" || got[len(got)-1] != "after" || !strings.Contains(got[1], "│") {
		t.Fatalf("got %q", got)
	}
	expect(t, 80, "| not a table\n| still text\nend\n", "| not a table", "| still text", "end")
	expect(t, 80, "- a\n\n| x | y |\n|---|---|\n| 1 | 2 |\n", "• a", "", "x │ y", "──┼──", "1 │ 2")
}

func TestParagraphIsCommittedInPieces(t *testing.T) {
	line := strings.Repeat("word ", 15) + "end\n"
	m := NewMarkdown(80)
	var committed []string
	var total int
	for range 3000 {
		committed = append(committed, m.Write(line)...)
		total += 16
	}
	if len(committed) == 0 {
		t.Fatal("a 200 KB paragraph was never committed")
	}
	committed = append(committed, m.Flush()...)
	assertFits(t, 80, committed)
	words := len(strings.Fields(strings.Join(plainAll(committed), " ")))
	if words != 3000*16 {
		t.Fatalf("words = %d, want %d", words, 3000*16)
	}
	if len(m.para.text) != 0 {
		t.Fatalf("buffer not released: %d bytes", len(m.para.text))
	}
}

func TestVeryLongLineIsChunked(t *testing.T) {
	long := strings.Repeat("日本語 ", 40000)
	whole := feedChunks(60, []string{long + "\nnext\n"})
	assertFits(t, 60, whole)
	if got := feedChunks(60, byLines(long+"\nnext\n")); !slices.Equal(whole, got) {
		t.Fatal("chunked output differs by fragmenting")
	}
	m := NewMarkdown(60)
	for i := 0; i < len(long); i += 7 {
		m.Write(long[i:min(i+7, len(long))])
		if len(m.partial) > maxChunk+8 {
			t.Fatalf("partial grew to %d bytes", len(m.partial))
		}
	}
}

const mixedDoc = "# Title with `code`\n\nIntro paragraph with **bold\nacross lines** and a [link](https://example.com/a/very/long/url/path) plus 日本語のテキスト and 👍🏽 emoji.\n" +
	"- item one that is long enough to wrap around the width\n  - nested *item* with more text that wraps\n    1. deep ordered with a lot of words in it\n- [ ] task\n\n" +
	"> quote with **strong\n> text** continuing\n> > nested quote that is quite long and wraps\n\n" +
	"Hard  \nbreak and `inline\ncode` spans.\n\n---\n\n| a | b |\n|---|--:|\n| 日本 | 👍🏽 |\n\nSetext\n======\n\nend &amp; done"

func TestWidthInvariantAndModes(t *testing.T) {
	for _, width := range []int{12, 17, 24, 40, 80} {
		got := all(t, width, mixedDoc)
		assertFits(t, width, got)
		if len(got) < 10 {
			t.Fatalf("too few lines at %d: %q", width, got)
		}
	}
}

func TestPendingFitsWidth(t *testing.T) {
	for _, width := range []int{12, 30} {
		m := NewMarkdown(width)
		for i := 0; i < len(mixedDoc); i++ {
			m.Write(mixedDoc[i : i+1])
			assertFits(t, width, m.Pending())
		}
	}
}

func TestControlCharactersInNewConstructs(t *testing.T) {
	evil := "\x1b[2J\x07\u009b"
	doc := "# " + evil + "\n- " + evil + "\n> " + evil + "\n[" + evil + "](" + evil + ")\n`" + evil + "`\n&#27;\n    " + evil + "\n"
	for _, mode := range [][]string{{doc}, byBytes(doc)} {
		for _, l := range feedChunks(80, mode) {
			if strings.ContainsAny(plain(l), "\x1b\x07\u009b") {
				t.Fatalf("control character in %q", l)
			}
		}
	}
}

func TestPlainText(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"**bold** and `code` and [link](https://x.y)", "bold and code and link"},
		{"# Heading\n\n- item *one*\n- item two\n\n> quote", "Heading item one item two quote"},
		{"```go\nx := 1\n```\nafter", "x := 1 after"},
		{"| a | b |\n|---|---|\n| 1 | 2 |", "a b 1 2"},
		{"plain text", "plain text"},
		{"1. first\n2. second", "first second"},
		{"![img](p.png) &amp; \\*lit\\*", "[image: img] & *lit*"},
		{"\x1b[31mred", `\x1b[31mred`},
		{"2 * 3 and *args", "2 * 3 and *args"},
	} {
		if got := PlainText(c.in); got != c.want {
			t.Errorf("PlainText(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestRandomDocumentsAreStableAndFit(t *testing.T) {
	pieces := []string{
		"plain words here", "**bold", "text** and *it*", "- item", "  - nested item", "   - deeper item", "1. one", "   2. two", "> quote", "> > deep",
		"", "", "# Heading", "---", "| a | b |", "|---|---|", "| 日本 | 👍🏽 |", "text  ", "back\\", "`code", "span` here",
		"[link](https://example.com/long/path/to/a/page) trailing words", "- [x] done", "Title", "=====", "&amp; &#65;", "~~gone~~", "***",
	}
	rng := rand.New(rand.NewPCG(7, 11))
	for range 300 {
		var doc strings.Builder
		for range 4 + rng.IntN(20) {
			doc.WriteString(pieces[rng.IntN(len(pieces))])
			doc.WriteString("\n")
		}
		d := doc.String()
		width := []int{12, 20, 33, 80}[rng.IntN(4)]
		got := all(t, width, d)
		for _, l := range got {
			if w := displayWidth(l); w > width {
				t.Fatalf("line %q is %d cells wide, width %d, doc %q", plain(l), w, width, d)
			}
		}
	}
}

func TestRowBreaksReplayOnlyActiveStyles(t *testing.T) {
	body := styleBold + "one " + styleBoldOff + styleLink + "two three" + styleLinkOff + " " + "\x1b[38;5;99m" + "four five" + "\x1b[39m"
	rows := wrapWords(body, 9, "", "")
	if len(rows) < 3 {
		t.Fatalf("rows = %q", rows)
	}
	if strings.Contains(rows[1], styleBold) || strings.Contains(rows[1], "\x1b[22m") {
		t.Fatalf("switched-off bold replayed: %q", rows[1])
	}
	if !strings.HasPrefix(rows[1], "\x1b[4;34m") {
		t.Fatalf("link style not replayed: %q", rows[1])
	}
	last := rows[len(rows)-1]
	if !strings.HasPrefix(last, "\x1b[38;5;99m") {
		t.Fatalf("extended color not replayed: %q", rows)
	}
}
