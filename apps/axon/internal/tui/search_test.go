package tui

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func newSearchOn(tr *Transcript, q string) *Search {
	s := newSearch()
	s.setQuery(q, tr)
	return s
}

func TestPlainTextStripsStyles(t *testing.T) {
	line := styleBold + "he" + StyleError + "llo" + styleReset + " wörld" + styleHeading + "!" + styleReset
	if got := plainText(line); got != "hello wörld!" {
		t.Errorf("got %q", got)
	}
	if got := plainText("日本 語"); got != "日本 語" {
		t.Errorf("got %q", got)
	}
	stored := storedLine("a\x1bb" + styleBold + "c\td")
	var want strings.Builder
	scan(stored, func(tk token) {
		if tk.kind != tokEsc {
			want.WriteString(tk.s)
		}
	})
	if got := plainText(stored); got != want.String() {
		t.Errorf("plainText %q differs from the scan of %q: %q", got, stored, want.String())
	}
}

func TestSmartCaseAndLiteralMatching(t *testing.T) {
	cases := []struct {
		text, query string
		want        []int
	}{
		{"Foo foo FOO", "foo", []int{0, 4, 8}},
		{"Foo foo FOO", "Foo", []int{0}},
		{"Foo foo FOO", "fOO", nil},
		{"a.b axb", "a.b", []int{0}},
		{"aaaa", "aa", []int{0, 2}},
		{"ÄBC äbc", "äbc", []int{0, 5}},
		{"İ x", "x", []int{3}},
		{"anything", "", nil},
	}
	for _, c := range cases {
		needle, fold := smartCase(c.query)
		if got := lineMatches(c.text, needle, fold); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q in %q: got %v, want %v", c.query, c.text, got, c.want)
		}
	}
}

func TestMatchesAreOverVisibleTextAndNeverSpanLines(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append(styleBold+"fo"+styleReset+"o bar", "fo", "o", styleBold+"foo")
	s := newSearchOn(tr, "foo")
	want := []match{{0, 0}, {3, 0}}
	if !reflect.DeepEqual(s.matches, want) {
		t.Errorf("got %v, want %v", s.matches, want)
	}
	if e := newSearchOn(tr, ""); len(e.matches) != 0 || e.countText() != "0/0" {
		t.Errorf("empty query matched %v", e.matches)
	}
}

func TestSyncDropsLinesAndFollowsAppends(t *testing.T) {
	tr := NewTranscript(5, 1<<20)
	for i := 0; i < 5; i++ {
		tr.Append(fmt.Sprintf("hit %d", i))
	}
	s := newSearchOn(tr, "hit")
	s.cur = 3
	tr.Append("hit 5", "none")
	s.sync(tr)
	if len(s.matches) != 4 || s.matches[0].seq != 2 || s.matches[3].seq != 5 {
		t.Fatalf("matches %v", s.matches)
	}
	if s.cur != 1 {
		t.Errorf("cur %d, want it to keep pointing at the same match", s.cur)
	}
	tr.Append("a", "b", "c", "d", "e")
	s.sync(tr)
	if len(s.matches) != 0 || s.cur != 0 {
		t.Errorf("matches %v cur %d", s.matches, s.cur)
	}
	tr.SetTail([]string{"hit tail"})
	s.sync(tr)
	if len(s.matches) != 1 || s.matches[0].seq != tr.base+tr.r.n {
		t.Errorf("tail matches %v", s.matches)
	}
	tr.SetTail([]string{"x"})
	tr.Append("hit")
	s.sync(tr)
	if len(s.matches) != 1 || s.matches[0].seq != tr.base+tr.r.n-1 {
		t.Errorf("after the tail was committed %v", s.matches)
	}
}

func TestMatchCap(t *testing.T) {
	tr := NewTranscript(5000, 1<<20)
	for i := 0; i < 3000; i++ {
		tr.Append("x x x x x")
	}
	s := newSearchOn(tr, "x")
	if len(s.matches) != maxMatches || !s.capped || !strings.HasSuffix(s.countText(), "/10000+") {
		t.Errorf("%d matches, capped %v, %q", len(s.matches), s.capped, s.countText())
	}
}

func TestInitialMatchAndStep(t *testing.T) {
	ms := []match{{2, 0}, {2, 5}, {7, 1}, {9, 0}}
	for bottom, want := range map[int]int{1: 3, 2: 1, 6: 1, 7: 2, 20: 3} {
		if got := initialMatch(ms, bottom); got != want {
			t.Errorf("bottom %d: got %d, want %d", bottom, got, want)
		}
	}
	if initialMatch(nil, 3) != -1 {
		t.Error("no matches")
	}
	if stepIndex(3, 4, 1) != 0 || stepIndex(0, 4, -1) != 3 || stepIndex(1, 4, 1) != 2 || stepIndex(0, 0, 1) != 0 {
		t.Error("step does not wrap")
	}
}

func TestMatchRowAfterRewrap(t *testing.T) {
	line := "日本語" + styleBold + "abcdef" + styleReset
	cases := []struct{ off, width, row, col int }{
		{0, 5, 0, 0},
		{3, 5, 0, 2},
		{6, 5, 1, 0},
		{9, 5, 1, 2},
		{14, 5, 2, 2},
		{9, 100, 0, 6},
	}
	for _, c := range cases {
		if row, col := matchRow(line, c.off, c.width); row != c.row || col != c.col {
			t.Errorf("off %d width %d: got %d,%d want %d,%d", c.off, c.width, row, col, c.row, c.col)
		}
	}
	rows, _ := splitRows(line, 5)
	if got := plain(rows[2]); got != "def" {
		t.Errorf("rows %q disagree with matchRow", rows)
	}
}

func TestHighlightKeepsStyles(t *testing.T) {
	line := styleBold + "hello world" + styleReset
	got := highlightLine(line, []hlSpan{{3, 7, false}})
	want := styleBold + "hel" + searchOther + "lo w" + styleReset + styleBold + "orld" + styleReset
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	got = highlightLine(line, []hlSpan{{3, 7, true}})
	if !strings.Contains(got, searchCurrent+"lo w"+styleReset+styleBold+"orld") {
		t.Errorf("current: %q", got)
	}
	if plain(got) != "hello world" {
		t.Errorf("text changed: %q", plain(got))
	}
}

func TestHighlightAcrossStyleChangesAndEdges(t *testing.T) {
	line := "ab" + styleBold + "cd" + styleReset + "ef"
	got := highlightLine(line, []hlSpan{{1, 5, false}})
	want := "a" + searchOther + "b" + styleBold + searchOther + "cd" + styleReset + searchOther + "e" + styleReset + "f"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if got := highlightLine("ab", []hlSpan{{1, 2, false}}); got != "a"+searchOther+"b"+styleReset {
		t.Errorf("at the end: %q", got)
	}
	if got := highlightLine("áb", []hlSpan{{0, 1, false}}); got != searchOther+"á"+styleReset+"b" {
		t.Errorf("cluster: %q", got)
	}
	if got := highlightLine("aa", []hlSpan{{0, 1, true}, {1, 2, false}}); got != searchCurrent+"a"+styleReset+searchOther+"a"+styleReset {
		t.Errorf("adjacent: %q", got)
	}
}

func TestHighlightedViewWrapsMatchAcrossRowsAndWideCharacters(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("日本語日本語 needle 日本", "other")
	s := newSearchOn(tr, "needle")
	rows, below := tr.markedView(8, 5, s, nil)
	if below != 0 || len(rows) != 4 {
		t.Fatalf("rows %q below %d", rows, below)
	}
	var marked []string
	for _, r := range rows {
		if strings.Contains(r, searchCurrent) {
			marked = append(marked, plain(r))
		}
	}
	if !reflect.DeepEqual(marked, []string{"本語 nee", "dle 日本"}) {
		t.Errorf("marked rows %q in %q", marked, rows)
	}
	narrow, _ := tr.markedView(3, 20, newSearchOn(tr, "eed"), nil)
	var got []string
	for _, r := range narrow {
		if strings.Contains(r, searchCurrent) {
			got = append(got, plain(r))
		}
	}
	if !reflect.DeepEqual(got, []string{"nee", "dle"}) {
		t.Errorf("rows %q", got)
	}
	for _, r := range narrow {
		if w := displayWidth(r); w > 3 {
			t.Errorf("row %q is %d cells", r, w)
		}
	}
	if tr.lineAt(0) != "日本語日本語 needle 日本" {
		t.Errorf("the stored line changed")
	}
}

func TestRevealScrollsOnlyWhenHidden(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 50; i++ {
		tr.Append(lineN(i))
	}
	tr.hold = true
	tr.layout(40, 10)
	tr.reveal(45, 0, 40, 10)
	if rows, _ := tr.View(40, 10); rowsText(rows) != "line 40|line 41|line 42|line 43|line 44|line 45|line 46|line 47|line 48|line 49" {
		t.Errorf("visible match moved the view: %s", rowsText(rows))
	}
	tr.reveal(10, 0, 40, 10)
	rows, below := tr.View(40, 10)
	if first := plain(rows[0]); first != "line 7" || below != 33 {
		t.Errorf("first %q below %d", first, below)
	}
	tr.Append("more")
	if rows2, _ := tr.View(40, 10); plain(rows2[0]) != "line 7" {
		t.Errorf("the view followed new output while held")
	}
	tr.hold = false
	tr.reveal(49, 0, 40, 10)
	tr.ScrollBottom()
	if !tr.Following() {
		t.Error("not following after release")
	}
}

func TestHoldKeepsViewAtTheEndFromFollowing(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 30; i++ {
		tr.Append(lineN(i))
	}
	tr.hold = true
	tr.layout(40, 10)
	tr.Append("new 1", "new 2")
	rows, below := tr.View(40, 10)
	if plain(rows[9]) != "line 29" || below != 2 {
		t.Errorf("last %q below %d", plain(rows[9]), below)
	}
}

func TestSearchBarLayout(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	tr.Append("foo", "foo", "foo")
	s := newSearchOn(tr, "foo")
	s.cur = 2
	full := "search: foo▏"
	hint := "3/3 · enter next · shift+enter prev · esc close"
	for _, c := range []struct {
		w     int
		right string
	}{
		{100, hint},
		{40, "3/3 · esc close"},
		{25, "3/3"},
		{16, ""},
	} {
		got := plain(s.bar(c.w))
		if !strings.HasPrefix(got, full) || !strings.HasSuffix(got, c.right) || displayWidth(got) > c.w {
			t.Errorf("width %d: %q, want %q at the right", c.w, got, c.right)
		}
		if c.right == "" && strings.Contains(got, "3/3") {
			t.Errorf("width %d: %q keeps the count", c.w, got)
		}
	}
	if got := plain(s.bar(12)); displayWidth(got) > 12 {
		t.Errorf("tiny: %q", got)
	}
	long := newSearchOn(tr, strings.Repeat("日", 40))
	if got := plain(long.bar(30)); displayWidth(got) > 30 || !strings.Contains(got, "…日") || !strings.HasSuffix(got, "▏") {
		t.Errorf("long query %q", got)
	}
	s.query = ""
	if got := plain(s.bar(60)); !strings.Contains(got, "search: ▏") {
		t.Errorf("empty query %q", got)
	}
}

func TestEditQuery(t *testing.T) {
	s := newSearch()
	apply := func(k Key) {
		if q, ok := s.edit(k); ok {
			s.query = q
		}
	}
	apply(Key{Rune: 'a'})
	apply(Key{Rune: '日'})
	apply(Key{Rune: 'x', Alt: true})
	apply(Key{Name: "left"})
	apply(Key{Paste: "b\nc\x1b"})
	if s.query != "a日b c" {
		t.Errorf("query %q", s.query)
	}
	apply(Key{Name: "backspace"})
	if s.query != "a日b " {
		t.Errorf("query %q", s.query)
	}
	apply(Key{Name: "ctrl+u"})
	if s.query != "" {
		t.Errorf("query %q", s.query)
	}
}

func searchFrame(w, h int, tr *Transcript, s *Search) frameInput {
	return frameInput{
		w: w, h: h, tr: tr, search: s, box: box(2), boxRow: 1,
		hintLeft: strings.Repeat("h", 200), status: strings.Repeat("s", 200),
	}
}

func TestSearchFrameShowsBarHighlightsAndHidesCursor(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 40; i++ {
		tr.Append(fmt.Sprintf("row %d needle", i))
	}
	s := newSearchOn(tr, "needle")
	s.cur = len(s.matches) - 1
	in := searchFrame(80, 20, tr, s)
	f := composeFrame(in)
	if f.cursor {
		t.Error("the box cursor is shown while searching")
	}
	bar := screenText(f.rows)[f.viewH+1+len(in.box)]
	if !strings.Contains(bar, "search: needle▏") || !strings.Contains(bar, "40/40 · enter next") {
		t.Errorf("bar %q", bar)
	}
	if n := strings.Count(strings.Join(f.rows, "\n"), searchCurrent); n != 1 {
		t.Errorf("%d current highlights, want 1", n)
	}
	if n := strings.Count(strings.Join(f.rows, "\n"), searchOther); n != f.viewH-1 {
		t.Errorf("%d other highlights, want %d", n, f.viewH-1)
	}
	in.search = nil
	if g := composeFrame(in); strings.Contains(strings.Join(g.rows, "\n"), searchOther) || !g.cursor {
		t.Error("highlights or hidden cursor remain after closing")
	}
}

func TestSearchFrameRowsNeverExceedWidth(t *testing.T) {
	for _, w := range []int{1, 5, 30, 59, 60, 100} {
		for _, start := range []bool{false, true} {
			tr := NewTranscript(100, 1<<20)
			tr.Append(strings.Repeat("日本x", 40), "x"+styleBold+strings.Repeat("xx", 100)+styleReset)
			s := newSearchOn(tr, "x")
			in := searchFrame(w, 14, tr, s)
			in.start, in.header = start, StartHeader(w, "dev", false)
			in.queue = []string{strings.Repeat("q", 200)}
			s.query = strings.Repeat("日", 100)
			for _, r := range composeFrame(in).rows {
				if displayWidth(strings.ReplaceAll(r, eraseLine, "")) > w {
					t.Errorf("width %d start %v: row %q is %d cells", w, start, r, displayWidth(r))
				}
			}
		}
	}
}

func BenchmarkScanFullBuffer(b *testing.B) {
	tr := NewTranscript(MaxTranscriptLines, MaxTranscriptBytes)
	word := styleBold + "alpha" + styleReset + " beta gamma Delta epsilon zeta eta theta iota kappa lambda mu nu xi omicron pi rho sigma tau "
	for tr.Len() < MaxTranscriptLines && tr.Bytes()+len(word)*8 < MaxTranscriptBytes {
		tr.Append(strings.Repeat(word, 8))
	}
	b.Logf("%d lines, %d bytes", tr.Len(), tr.Bytes())
	for _, q := range []string{"zzz", "Delta", "tau"} {
		b.Run(q, func(b *testing.B) {
			s := newSearch()
			for i := 0; i < b.N; i++ {
				s.setQuery(q, tr)
			}
			b.Logf("%d matches", len(s.matches))
		})
	}
}

func searchScreen(lines int) *Screen {
	s := &Screen{tr: NewTranscript(1000, 1<<20), viewW: 84, viewH: 10}
	for i := 0; i < lines; i++ {
		s.tr.Append(fmt.Sprintf("row %d alpha", i))
	}
	return s
}

func typeQuery(s *Screen, q string) {
	for _, r := range q {
		s.SearchKey(Key{Rune: r})
	}
}

func TestEveryPrefixOfAQueryLandsOnTheSameMatch(t *testing.T) {
	s := searchScreen(60)
	s.OpenSearch()
	typeQuery(s, "row 3")
	if got := s.search.countText(); got != "11/11" {
		t.Errorf("%s", got)
	}
	s = searchScreen(60)
	s.tr.Scroll(-30, 80, 10)
	s.OpenSearch()
	typeQuery(s, "row 1")
	want := s.search.countText()
	s.SearchKey(Key{Name: "ctrl+u"})
	typeQuery(s, "r")
	typeQuery(s, "ow 1")
	if got := s.search.countText(); got != want {
		t.Errorf("typing in two steps gave %s, once %s", got, want)
	}
}

func TestSearchStepsWrapAndKeepTheViewHeld(t *testing.T) {
	s := searchScreen(60)
	s.OpenSearch()
	typeQuery(s, "row 5")
	if s.search.countText() != "11/11" {
		t.Fatalf("%s", s.search.countText())
	}
	s.SearchKey(Key{Name: "enter"})
	if s.search.countText() != "1/11" {
		t.Errorf("enter did not wrap: %s", s.search.countText())
	}
	s.SearchKey(Key{Name: "ctrl+p"})
	if s.search.countText() != "11/11" {
		t.Errorf("previous did not wrap: %s", s.search.countText())
	}
	s.SearchKey(Key{Name: "up"})
	s.SearchKey(Key{Name: "down"})
	s.SearchKey(Key{Name: "ctrl+n"})
	if s.search.countText() != "1/11" {
		t.Errorf("%s", s.search.countText())
	}
	rows, _ := s.tr.View(80, 10)
	if !strings.Contains(rowsText(rows), "row 5 alpha") {
		t.Errorf("the first match is not shown: %s", rowsText(rows))
	}
	s.tr.Append("fresh")
	if s.tr.Following() {
		t.Error("following while searching")
	}
	s.CloseSearch()
	if s.search != nil || s.tr.hold {
		t.Error("still open")
	}
	s.SearchKey(Key{Rune: 'x'})
}
