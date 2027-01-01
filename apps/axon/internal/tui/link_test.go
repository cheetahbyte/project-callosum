package tui

import (
	"slices"
	"strings"
	"testing"
)

const longURL = "https://example.com/a/very/long/path/that/keeps/going/and/going?query=value&other=thing"

func assertBalanced(t *testing.T, rows []string) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	t.Helper()
	for i, r := range rows {
		open := false
		for _, tk := range tokens(r) {
			if tk.kind != tokEsc || !isLinkSeq(tk.s) {
				continue
			}
			if isLinkClose(tk.s) {
				if !open {
					t.Fatalf("row %d closes a link that is not open: %q", i, r)
				}
				open = false
			} else {
				if open {
					t.Fatalf("row %d opens a link inside a link: %q", i, r)
				}
				open = true
			}
		}
		if open {
			t.Fatalf("row %d leaves a link open: %q", i, r)
		}
	}
}

func TestCleanURLHostile(t *testing.T) {
	for _, u := range []string{
		"https://x.y/\x1b\\evil",
		"https://x.y/\x07bell",
		"https://x.y/a\nb\rc",
		"https://x.y/a;b;c",
		"https://x.y/\x1b]8;;http://evil\x1b\\",
		"https://x.y/é ü",
		"https://x.y/\x9c\x7f",
	} {
		got := linkOpen(u)
		if got == "" {
			t.Fatalf("%q: no link", u)
		}
		if n := linkSeqLen(got); n != len(got) {
			t.Fatalf("%q: sequence %q not recognized as a whole (%d of %d)", u, got, n, len(got))
		}
		body := got[len(linkPrefix) : len(got)-len(linkEnd)]
		if strings.ContainsAny(body, "\x1b\x07\n\r\u009c") {
			t.Fatalf("%q: control character in %q", u, got)
		}
		if strings.Count(got, "\x1b") != 2 {
			t.Fatalf("%q: extra escape in %q", u, got)
		}
	}
	if got, _ := cleanURL("https://x.y/a b"); got != "https://x.y/a%20b" {
		t.Fatalf("space: %q", got)
	}
	if got, _ := cleanURL("https://x.y/é"); got != "https://x.y/%C3%A9" {
		t.Fatalf("non-ASCII: %q", got)
	}
	if got, _ := cleanURL("https://x.y/a;b"); got != "https://x.y/a;b" {
		t.Fatalf("semicolon: %q", got)
	}
}

func TestLinkOpenRefusals(t *testing.T) {
	for _, u := range []string{"", "javascript:alert(1)", "./rel.md", "#anchor", "ftp://x", "https://", "https://" + strings.Repeat("a", maxLinkBytes)} {
		if got := linkOpen(u); got != "" {
			t.Errorf("%.40q: got %q", u, got)
		}
	}
	for _, u := range []string{"http://x", "HTTPS://x", "mailto:a@b.c", "file:///tmp/x"} {
		if linkOpen(u) == "" {
			t.Errorf("%q: no link", u)
		}
	}
	long := "https://x.y/" + strings.Repeat("a", maxLinkBytes)
	if got := linkWrap(long, "text"); got != "text" {
		t.Errorf("long link drawn with OSC 8: %q", got)
	}
}

func TestLinkSequencesHaveNoWidth(t *testing.T) {
	s := linkWrap("https://x.y/a", "abc")
	if w := displayWidth(s); w != 3 {
		t.Fatalf("width %d", w)
	}
	if got := truncate(s, 3); displayWidth(got) != 3 {
		t.Fatalf("truncate fitting text: %q", got)
	}
}

func TestSafeLineKeepsOnlyOwnLinks(t *testing.T) {
	own := linkWrap("https://x.y", "ok")
	if got := safeLine(own); got != own {
		t.Fatalf("own link changed: %q", got)
	}
	for _, forged := range []string{
		"\x1b]8;;https://evil.example\x1b\\x",
		"\x1b]8;id=guess;https://evil.example\x1b\\x",
		"\x1b]8;" + linkID() + ";https://evil\x07x",
		"\x1b]8;" + linkID() + ";https://evil\x1b]8;;\x1b\\x",
		"\x1b]52;c;aGk=\x07",
	} {
		got := safeLine(forged)
		if strings.Count(got, "\x1b") != strings.Count(forged, "\x1b")-countRecognized(forged) && strings.Contains(got, "\x1b]") && !strings.Contains(forged, linkPrefix+";;") {
			t.Errorf("%q passed as %q", forged, got)
		}
		for _, tk := range tokens(got) {
			if tk.kind == tokEsc && isLinkSeq(tk.s) && !isLinkClose(tk.s) {
				t.Errorf("%q: forged opener passed: %q", forged, got)
			}
		}
		if strings.Contains(got, "\x07") {
			t.Errorf("%q: BEL passed: %q", forged, got)
		}
	}
}

func countRecognized(s string) int {
	n := 0
	for _, tk := range tokens(s) {
		if tk.kind == tokEsc {
			n++
		}
	}
	return n
}

func TestSafeLineClosesOpenLink(t *testing.T) {
	got := safeLine(linkOpen("https://x.y") + "text")
	if !strings.HasSuffix(got, linkClose) {
		t.Fatalf("link left open: %q", got)
	}
	assertBalanced(t, []string{got})
}

func TestForgedLinkInModelTextStaysVisible(t *testing.T) {
	for _, doc := range []string{
		"a \x1b]8;;javascript:evil\x1b\\click\x1b]8;;\x1b\\ b\n",
		"[x](https://x.y/\x1b\\\x1b]8;;http://evil\x07)\n",
	} {
		for _, r := range render(80, Sanitize(doc)) {
			for _, tk := range tokens(r) {
				if tk.kind == tokEsc && isLinkSeq(tk.s) && !isLinkClose(tk.s) && !strings.HasPrefix(linkURL(tk.s), "https://x.y/") {
					t.Fatalf("forged link in %q", r)
				}
			}
			if strings.Contains(r, "\x07") {
				t.Fatalf("BEL in %q", r)
			}
		}
	}
	got := plainAll(render(80, Sanitize("a \x1b]8;;javascript:evil\x1b\\click b\n")))
	if got[0] != `a \x1b]8;;javascript:evil\x1b\click b` {
		t.Fatalf("forged sequence not shown as text: %q", got)
	}
}

func TestMarkdownLinksAreHyperlinks(t *testing.T) {
	cases := []struct{ doc, url, text string }{
		{"[text](https://x.y/a)\n", "https://x.y/a", "text (https://x.y/a)"},
		{"[https://x.y](https://x.y)\n", "https://x.y", "https://x.y"},
		{"<https://x.y/a>\n", "https://x.y/a", "https://x.y/a"},
		{"<mailto:a@b.c>\n", "mailto:a@b.c", "mailto:a@b.c"},
		{"see https://x.y/a.\n", "https://x.y/a", "see https://x.y/a."},
		{"(https://x.y/a)\n", "https://x.y/a", "(https://x.y/a)"},
		{"[https://x.y/a]\n", "https://x.y/a", "[https://x.y/a]"},
		{"https://x.y/a(b)\n", "https://x.y/a(b)", "https://x.y/a(b)"},
		{"https://x.y/a?q=[1]\n", "https://x.y/a?q=[1]", "https://x.y/a?q=[1]"},
		{"go to file:///tmp/a.txt, now\n", "file:///tmp/a.txt", "go to file:///tmp/a.txt, now"},
		{"mail mailto:a@b.c!\n", "mailto:a@b.c", "mail mailto:a@b.c!"},
		{"a, https://x.y/a;\n", "https://x.y/a", "a, https://x.y/a;"},
	}
	for _, c := range cases {
		rows := render(80, c.doc)
		if len(rows) != 1 {
			t.Fatalf("%q: %q", c.doc, rows)
		}
		assertBalanced(t, rows)
		spans := rowLinks(rows[0])
		if len(spans) != 1 || spans[0].url != c.url {
			t.Errorf("%q: spans %v want %q", c.doc, spans, c.url)
		}
		if got := plain(rows[0]); got != strings.TrimSuffix(c.text, "\n") {
			t.Errorf("%q: text %q want %q", c.doc, got, c.text)
		}
	}
}

func TestMarkdownLinkCoversTextAndAddress(t *testing.T) {
	rows := render(80, "x [text](https://x.y/a) y\n")
	spans := rowLinks(rows[0])
	if len(spans) != 1 || spans[0].start != 2 || spans[0].end != 2+len("text (https://x.y/a)") {
		t.Fatalf("spans %v", spans)
	}
}

func TestNoLinkFor(t *testing.T) {
	for _, doc := range []string{
		"[a](./rel.md)\n", "[a](#top)\n", "[a](javascript:alert(1))\n", "wordhttp://x.y\n", "`https://x.y`\n", "[a](ftp://x.y)\n",
		"```\nhttps://x.y\n```\n",
	} {
		for _, r := range render(80, doc) {
			if strings.Contains(r, linkPrefix) {
				t.Errorf("%q: link in %q", doc, r)
			}
		}
	}
	m := NewMarkdown(80)
	m.SetLinks(false)
	for _, r := range append(m.Write("[a](https://x.y) https://x.y <https://x.y>\n"), m.Flush()...) {
		if strings.Contains(r, linkPrefix) {
			t.Errorf("links off: %q", r)
		}
	}
	if got := StripInline("[a](https://x.y) https://x.y"); strings.Contains(got, "\x1b") {
		t.Errorf("StripInline: %q", got)
	}
}

func TestLinkInLabelIsNotNested(t *testing.T) {
	rows := render(80, "[see https://a.b here](https://c.d)\n")
	assertBalanced(t, rows)
	if spans := rowLinks(rows[0]); len(spans) != 1 || spans[0].url != "https://c.d" {
		t.Fatalf("spans %v", spans)
	}
}

func TestWrappedLinkClosesAndReopensPerRow(t *testing.T) {
	for _, width := range []int{70, 40, 30, 15} {
		doc := "intro [label text](" + longURL + ") outro\n"
		rows := render(width, doc)
		if len(rows) < 2 {
			t.Fatalf("width %d: %d rows", width, len(rows))
		}
		assertBalanced(t, rows)
		opened := 0
		for i, r := range rows {
			if displayWidth(r) > width {
				t.Fatalf("width %d: row %d is wider: %q", width, i, r)
			}
			if len(rowLinks(r)) > 0 {
				opened++
			}
		}
		if opened < 2 {
			t.Fatalf("width %d: link on %d rows", width, opened)
		}
		squash := func(rs []string) string { return strings.Join(strings.Fields(plain(strings.Join(rs, " "))), "") }
		if want, got := squash(render(500, doc)), squash(rows); want != got {
			t.Fatalf("width %d: text differs:\n%q\n%q", width, got, want)
		}
	}
}

func TestSplitRowsOverTwoAndThreeRows(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	text := "0123456789abcdefghij"
	for _, width := range []int{12, 8} {
		line := "ab " + linkWrap("https://x.y/p", styleLink+text+styleLinkOff) + " cd"
		rows, widths := splitRows(line, width)
		assertBalanced(t, rows)
		var visible strings.Builder
		for i, r := range rows {
			visible.WriteString(plain(r))
			if widths[i] != displayWidth(r) || widths[i] > width {
				t.Fatalf("row %d: width %d, measured %d", i, widths[i], displayWidth(r))
			}
		}
		if visible.String() != "ab "+text+" cd" {
			t.Fatalf("text changed: %q", visible.String())
		}
		if width == 8 && len(rows) < 3 {
			t.Fatalf("%d rows", len(rows))
		}
		for _, r := range rows[1 : len(rows)-1] {
			if spans := rowLinks(r); len(spans) != 1 || spans[0].url != "https://x.y/p" {
				t.Fatalf("middle row %q: %v", r, spans)
			}
		}
		if strings.Count(rows[1], styleLink) == 0 && !strings.Contains(rows[1], "\x1b[4;34m") {
			t.Fatalf("underline not replayed: %q", rows[1])
		}
	}
}

func TestWrapWordsKeepsLinkOutOfIndent(t *testing.T) {
	rows := wrapWords(linkWrap("https://x.y", "aaa bbb ccc ddd eee"), 9, "- ", "  ")
	assertBalanced(t, rows)
	for i, r := range rows {
		spans := rowLinks(r)
		if len(spans) != 1 || spans[0].start != 2 {
			t.Fatalf("row %d %q: %v", i, r, spans)
		}
	}
}

func TestTruncateInsideLink(t *testing.T) {
	s := "x " + linkWrap("https://x.y", "abcdefghij") + " tail"
	got := truncate(s, 6)
	assertBalanced(t, []string{got})
	if plain(got) != "x abc…" {
		t.Fatalf("got %q", plain(got))
	}
	if spans := rowLinks(got); len(spans) != 1 || spans[0].start != 2 {
		t.Fatalf("spans %v", spans)
	}
}

func TestRewrapAfterResizeKeepsLinks(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append(render(200, "[label]("+longURL+")\n")...)
	for _, w := range []int{120, 60, 25, 10} {
		rows, _ := tr.View(w, 20)
		assertBalanced(t, rows)
		n := 0
		for _, r := range rows {
			if displayWidth(r) > w {
				t.Fatalf("width %d: %q", w, r)
			}
			n += len(rowLinks(r))
		}
		if n == 0 {
			t.Fatalf("width %d: no link", w)
		}
	}
}

func TestSearchHighlightKeepsLink(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append(render(200, "see [label](https://x.y/a) now "+longURL+"\n")...)
	s := newSearchOn(tr, "label")
	if len(s.matches) != 1 {
		t.Fatalf("matches %d", len(s.matches))
	}
	rows, _ := tr.markedView(30, 10, s, nil)
	assertBalanced(t, rows)
	joined := strings.Join(rows, "\n")
	if !strings.Contains(joined, searchCurrent) {
		t.Fatalf("no highlight: %q", joined)
	}
	if spans := rowLinks(rows[0]); len(spans) != 1 || spans[0].url != "https://x.y/a" {
		t.Fatalf("link lost on the highlighted row: %q", rows[0])
	}
	if s2 := newSearchOn(tr, "very/long"); len(s2.matches) == 0 {
		t.Fatal("search does not see the URL text")
	}
	if strings.Contains(plainText(tr.lineAt(0)), "\x1b") {
		t.Fatal("plainText kept an escape")
	}
}

func TestFrameWithLinksFitsAndRecordsSpans(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append(render(76, "start\n\n[label]("+longURL+") and "+longURL+"\n")...)
	for _, w := range []int{80, 50, 20} {
		f := composeFrame(frameInput{w: w, h: 14, tr: tr, box: box(1), boxRow: 1, status: "S"})
		if len(f.links) != len(f.rows) {
			t.Fatalf("links for %d of %d rows", len(f.links), len(f.rows))
		}
		assertBalanced(t, f.rows)
		found := 0
		for i, r := range f.rows {
			if cw := displayWidth(strings.TrimSuffix(r, eraseLine)); cw > w {
				t.Fatalf("width %d: row %d is %d wide: %q", w, i, cw, r)
			}
			for _, sp := range f.links[i] {
				if sp.end > w || sp.start >= sp.end {
					t.Fatalf("span %v on a %d wide window", sp, w)
				}
				found++
			}
		}
		if found == 0 {
			t.Fatalf("width %d: no spans", w)
		}
	}
}

func TestRowLinks(t *testing.T) {
	row := "ab" + linkWrap("https://x.y/1", "cde") + "f" + linkWrap("mailto:a@b.c", "gh")
	got := rowLinks(row)
	want := []linkSpan{{2, 5, "https://x.y/1"}, {6, 8, "mailto:a@b.c"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := rowLinks(linkOpen("https://x.y") + "日本"); !slices.Equal(got, []linkSpan{{0, 4, "https://x.y"}}) {
		t.Fatalf("wide: %v", got)
	}
	if got := rowLinks("plain"); got != nil {
		t.Fatalf("got %v", got)
	}
}

func TestLinkAtMapsCellsToLinks(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("ab " + linkWrap("https://x.y/p", "0123456789") + " cd")
	f := composeFrame(frameInput{w: 12, h: 12, tr: tr, box: box(1), boxRow: 1, status: "S"})
	row := -1
	for i, l := range f.links {
		if len(l) > 0 {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatal("no link row")
	}
	first := f.links[row][0]
	if got := linkAt(f.links, first.start, row); got != "https://x.y/p" {
		t.Fatalf("first cell: %q", got)
	}
	if got := linkAt(f.links, first.end-1, row); got != "https://x.y/p" {
		t.Fatalf("last cell: %q", got)
	}
	if got := linkAt(f.links, first.end, row); got != "" {
		t.Fatalf("cell after: %q", got)
	}
	if first.start > 0 {
		if got := linkAt(f.links, first.start-1, row); got != "" {
			t.Fatalf("cell before: %q", got)
		}
	}
	second := -1
	for i := row + 1; i < len(f.links); i++ {
		if len(f.links[i]) > 0 {
			second = i
			break
		}
	}
	if second < 0 {
		t.Fatal("the link did not wrap onto a second row")
	}
	if got := linkAt(f.links, f.links[second][0].start, second); got != "https://x.y/p" {
		t.Fatalf("second row: %q", got)
	}
	for _, c := range [][2]int{{-1, row}, {0, -1}, {0, len(f.links)}, {500, row}} {
		if got := linkAt(f.links, c[0], c[1]); got != "" {
			t.Fatalf("cell %v: %q", c, got)
		}
	}
}

func TestSpansReplacedAtEachFrame(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append(linkWrap("https://x.y", "link"))
	a := composeFrame(frameInput{w: 40, h: 10, tr: tr, box: box(1), boxRow: 1, status: "S"})
	tr.Reset()
	tr.Append("plain")
	b := composeFrame(frameInput{w: 40, h: 10, tr: tr, box: box(1), boxRow: 1, status: "S"})
	n := func(f frame) (n int) {
		for _, l := range f.links {
			n += len(l)
		}
		return n
	}
	if n(a) != 1 || n(b) != 0 || len(b.links) != 10 {
		t.Fatalf("spans %d then %d for %d rows", n(a), n(b), len(b.links))
	}
}
