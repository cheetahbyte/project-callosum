package tui

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
)

// fakeLog is a history of one line per entry at offsets 0, 1, 2, ...
type fakeLog struct {
	n      int // entries persisted
	page   int
	detail func(i int) bool // entries rendered for the detailed view only
}

func lineName(i int) string { return fmt.Sprintf("L%04d", i) }

func (f *fakeLog) load(n HistoryNeed) HistoryPage {
	var from, to int
	switch n.Dir {
	case HistoryOlder:
		to = int(n.At.Off)
		from = max(0, to-f.page)
	case HistoryNewer:
		from = int(n.At.Off)
		to = min(from+f.page, int(n.Limit.Off))
	case HistoryFirst:
		to = min(f.page, int(n.Limit.Off))
	}
	to = min(to, f.n)
	p := HistoryPage{Start: HistPos{Off: int64(from)}, End: HistPos{Off: int64(to)}}
	for i := from; i < to; i++ {
		text := lineName(i)
		if f.detail != nil && f.detail(i) {
			text = DetailMark + text
		}
		p.Lines = append(p.Lines, PageLine{Text: text})
	}
	return p
}

// settle loads pages until the view wants none.
func settle(t *testing.T, tr *Transcript, f *fakeLog, w, h int) {
	t.Helper()
	for i := 0; i < 100; i++ {
		n, ok := tr.need(w, h)
		if !ok {
			return
		}
		if !tr.addPage(f.load(n), n) {
			t.Fatalf("page for %+v did not fit", n)
		}
	}
	t.Fatal("pages never settle")
}

func topLine(tr *Transcript, w, h int) int {
	v := tr.layout(w, h)
	if len(v.rows) == 0 {
		return -1
	}
	n, err := strconv.Atoi(strings.TrimPrefix(v.rows[0], "L"))
	if err != nil {
		return -1
	}
	return n
}

func checkCap(t *testing.T, tr *Transcript) {
	t.Helper()
	if tr.Len() > tr.r.maxLines || tr.Bytes() > tr.r.maxBytes {
		t.Fatalf("holds %d lines and %d bytes, over the cap", tr.Len(), tr.Bytes())
	}
}

// resumed is a transcript showing the last 20 entries of a log of n, then
// live from n on.
func resumed(maxLines, n int) (*Transcript, *fakeLog) {
	f := &fakeLog{n: n, page: 30}
	tr := NewTranscript(maxLines, 1<<20)
	tr.mark(0, HistPos{Off: int64(n - 20)})
	for i := n - 20; i < n; i++ {
		tr.Append(lineName(i))
	}
	tr.mark(tr.base+tr.r.n, HistPos{Off: int64(n)})
	return tr, f
}

func TestTranscriptPagesUpToTheFirstEntryAndBackWithoutGaps(t *testing.T) {
	const w, h = 40, 5
	tr, f := resumed(100, 1000)
	if got := topLine(tr, w, h); got != 995 {
		t.Fatalf("top %d, want 995", got)
	}
	want := 995
	for want > 0 {
		tr.Scroll(-1, w, h)
		settle(t, tr, f, w, h)
		checkCap(t, tr)
		want--
		if got := topLine(tr, w, h); got != want {
			t.Fatalf("scrolled up to %d, want %d", got, want)
		}
	}
	tr.Scroll(-3, w, h)
	settle(t, tr, f, w, h)
	if got := topLine(tr, w, h); got != 0 {
		t.Fatalf("top %d past the first entry", got)
	}
	for want < 995 {
		tr.Scroll(1, w, h)
		settle(t, tr, f, w, h)
		checkCap(t, tr)
		want++
		if got := topLine(tr, w, h); got != want {
			t.Fatalf("scrolled down to %d, want %d", got, want)
		}
	}
	tr.Scroll(10, w, h)
	if !tr.Following() {
		t.Fatal("scrolling past the end does not follow")
	}
}

func TestTranscriptLiveOutputWhileReadingOldHistoryIsReachable(t *testing.T) {
	const w, h = 40, 5
	tr, f := resumed(100, 1000)
	tr.ScrollTop()
	settle(t, tr, f, w, h)
	if got := topLine(tr, w, h); got != 0 {
		t.Fatalf("Home shows %d, want 0", got)
	}
	// 300 entries arrive and are persisted while the view is on the oldest.
	for i := 1000; i < 1300; i++ {
		tr.mark(tr.base+tr.r.n, HistPos{Off: int64(i)})
		tr.Append(lineName(i))
		f.n = i + 1
		checkCap(t, tr)
	}
	if got := topLine(tr, w, h); got != 0 {
		t.Fatalf("live output moved the view to %d", got)
	}
	for want := 0; want < 1295; want++ {
		if got := topLine(tr, w, h); got != want {
			t.Fatalf("reading down shows %d, want %d", got, want)
		}
		tr.Scroll(1, w, h)
		settle(t, tr, f, w, h)
		checkCap(t, tr)
	}
	rows, below := tr.View(w, h)
	if below != 0 || rows[len(rows)-1] != lineName(1299) {
		t.Fatalf("end shows %v, %d below", rows, below)
	}
}

func TestTranscriptEndDropsADetachedWindow(t *testing.T) {
	const w, h = 40, 5
	tr, f := resumed(100, 1000)
	tr.ScrollTop()
	settle(t, tr, f, w, h)
	tr.ScrollBottom()
	if len(tr.opages) != 0 {
		t.Fatal("a window far from the end is kept after End")
	}
	rows, _ := tr.View(w, h)
	if rows[len(rows)-1] != lineName(999) {
		t.Fatalf("End shows %v", rows)
	}
	// A scroll stops at the top of what is held; the page it asks for lets
	// the next one go on.
	tr.Scroll(-30, w, h)
	if got := topLine(tr, w, h); got != 980 {
		t.Fatalf("scrolling past the lines held shows %d", got)
	}
	settle(t, tr, f, w, h)
	tr.Scroll(-15, w, h)
	if got := topLine(tr, w, h); got != 965 {
		t.Fatalf("after End, scrolling up shows %d, want 965", got)
	}
}

func TestTranscriptStalePagesAreRefused(t *testing.T) {
	const w, h = 40, 5
	tr, f := resumed(100, 1000)
	tr.Scroll(-20, w, h)
	n, ok := tr.need(w, h)
	if !ok {
		t.Fatal("no page wanted at the top")
	}
	tr.gen++ // a resize
	if tr.addPage(f.load(n), n) {
		t.Fatal("a page asked for before the resize was taken")
	}
	n.Dir = HistoryNewer
	n.Gen = tr.gen
	if tr.addPage(f.load(n), n) {
		t.Fatal("a page that continues nothing was taken")
	}
}

func TestTranscriptDropsRingLinesToTheNextMark(t *testing.T) {
	tr := NewTranscript(10, 1<<20)
	tr.mark(0, HistPos{Off: 0})
	tr.Append("a1", "a2", "a3")
	tr.mark(tr.base+tr.r.n, HistPos{Off: 7})
	for i := 0; i < 8; i++ {
		tr.Append(fmt.Sprint("b", i))
	}
	// Dropping a1 also drops a2 and a3, so that the ring starts at offset 7.
	if h, _ := tr.head(); h != (HistPos{Off: 7}) || tr.lineAt(tr.base) != "b0" {
		t.Fatalf("head %+v at %q", h, tr.lineAt(tr.base))
	}
	// Within the last mark the rows are counted.
	for i := 8; i < 12; i++ {
		tr.Append(fmt.Sprint("b", i))
	}
	if h, _ := tr.head(); h != (HistPos{Off: 7, Row: 2}) {
		t.Fatalf("head %+v", h)
	}
}

func TestTranscriptSearchCoversTheOlderWindow(t *testing.T) {
	const w, h = 40, 5
	tr, f := resumed(100, 1000)
	tr.ScrollTop()
	settle(t, tr, f, w, h)
	s := newSearch()
	s.setQuery("L0003", tr)
	if len(s.matches) != 1 || tr.lineAt(s.matches[0].seq) != "L0003" {
		t.Fatalf("matches %v", s.matches)
	}
	tr.Append("L0003 again")
	s.sync(tr)
	if len(s.matches) != 2 {
		t.Fatalf("matches after an append %v", s.matches)
	}
}

func TestTranscriptDroppedOlderLinesLeaveNoHiddenReferences(t *testing.T) {
	tr := NewTranscript(100, 1<<20)
	for i := 0; i < 3; i++ {
		p := HistoryPage{Start: HistPos{Off: int64(10 * i)}, End: HistPos{Off: int64(10*i + 10)}}
		for j := 0; j < 10; j++ {
			p.Lines = append(p.Lines, PageLine{Text: lineName(10*i + j), User: true})
		}
		lines, meta, bytes := pageLines(p.Lines)
		tr.insertPage(p, lines, meta, bytes, false)
	}
	tr.dropOlderPage(false)
	tr.dropOlderPage(true)
	if len(tr.olines) != 10 || tr.olines[0] != lineName(10) {
		t.Fatalf("held %v", tr.olines)
	}
	lines, meta := tr.olines[:cap(tr.olines)], tr.ometa[:cap(tr.ometa)]
	for i := len(tr.olines); i < len(lines); i++ {
		if lines[i] != "" {
			t.Fatalf("slot %d past the %d lines held still holds %q", i, len(tr.olines), lines[i])
		}
	}
	for i := len(tr.ometa); i < len(meta); i++ {
		if meta[i] != 0 {
			t.Fatalf("metadata slot %d past the lines held is %d", i, meta[i])
		}
	}
}

func TestTranscriptMarkForDroppedLinesCountsTheirRows(t *testing.T) {
	tr := NewTranscript(10, 1<<20)
	tr.mark(0, HistPos{Off: 100})
	for i := 0; i < 20; i++ {
		tr.Append(fmt.Sprint("x", i))
	}
	if tr.base != 10 {
		t.Fatalf("base %d", tr.base)
	}
	// Lines 3 on were rendered from offset 200, and 3 to 9 are dropped.
	tr.mark(3, HistPos{Off: 200})
	want := HistPos{Off: 200, Row: tr.base - 3}
	if h, _ := tr.head(); h != want {
		t.Fatalf("head %+v, want %+v", h, want)
	}
	tr.mark(tr.base+tr.r.n, HistPos{Off: 300})
	if h, _ := tr.head(); h != want {
		t.Fatalf("after a later mark head %+v, want %+v", h, want)
	}
	// The same seq given again keeps the place of its own line.
	tr2 := NewTranscript(10, 1<<20)
	tr2.mark(0, HistPos{Off: 100})
	for i := 0; i < 20; i++ {
		tr2.Append(fmt.Sprint("x", i))
	}
	tr2.mark(0, HistPos{Off: 150})
	if h, _ := tr2.head(); h != (HistPos{Off: 150, Row: 10}) {
		t.Fatalf("re-marked head %+v", h)
	}
	// The page asked for ends exactly where the ring starts.
	tr.Scroll(-1, 40, 5)
	tr.ScrollTop()
	tr.wantFirst = false
	tr.follow, tr.top = false, tr.base
	n, ok := tr.need(40, 5)
	if !ok || n.Dir != HistoryOlder || n.At != want {
		t.Fatalf("need %+v %v, want older at %+v", n, ok, want)
	}
}

// liveFull is a transcript of a log of n entries whose ring is nearly
// full of live, persisted output.
func liveFull(maxLines, n, live int) (*Transcript, *fakeLog) {
	tr, f := resumed(maxLines, n)
	for i := n; i < n+live; i++ {
		tr.mark(tr.base+tr.r.n, HistPos{Off: int64(i)})
		tr.Append(lineName(i))
		f.n = i + 1
	}
	return tr, f
}

func TestTranscriptPagesAFullRingWithoutGaps(t *testing.T) {
	const w, h = 40, 5
	// The cap holds two pages and a screen in its half for the older
	// window, as MaxTranscriptLines does.
	for _, live := range []int{60, 160, 175, 179, 180, 195, 300} {
		tr, f := liveFull(200, 1000, live)
		last := 1000 + live - 1
		tr.ScrollBottom()
		want := last - h + 1
		if got := topLine(tr, w, h); got != want {
			t.Fatalf("live %d: top %d, want %d", live, got, want)
		}
		for want > 0 {
			tr.Scroll(-1, w, h)
			settle(t, tr, f, w, h)
			checkCap(t, tr)
			want--
			if got := topLine(tr, w, h); got != want {
				t.Fatalf("live %d: scrolled up to %d, want %d", live, got, want)
			}
		}
		for want < last-h+1 {
			tr.Scroll(1, w, h)
			settle(t, tr, f, w, h)
			checkCap(t, tr)
			want++
			if got := topLine(tr, w, h); got != want {
				t.Fatalf("live %d: scrolled down to %d, want %d", live, got, want)
			}
		}
	}
}

func TestTranscriptRefusesAPageOverHalfTheCapOnce(t *testing.T) {
	const w, h = 40, 5
	tr := NewTranscript(100, 1000)
	tr.mark(0, HistPos{Off: 980})
	for i := 980; i < 1000; i++ {
		tr.Append(lineName(i))
	}
	tr.Scroll(-20, w, h)
	n, ok := tr.need(w, h)
	if !ok || n.Dir != HistoryOlder {
		t.Fatalf("need %+v %v", n, ok)
	}
	p := HistoryPage{Start: HistPos{Off: 979}, End: n.At, Lines: []PageLine{{Text: strings.Repeat("x", 501)}}}
	if tr.addPage(p, n) {
		t.Fatal("a page over half the cap in bytes was taken")
	}
	checkCap(t, tr)
	if again, ok := tr.need(w, h); ok {
		t.Fatalf("the refused page is asked for again: %+v", again)
	}
	tr.gen++ // a resize renders pages again
	if _, ok := tr.need(w, h); !ok {
		t.Fatal("after a resize the page is not asked for")
	}
}
