package tui

import "strings"

// The transcript pages the session history. Its lines are the ring, which ends
// with the newest output, and the older window, pages of the history rendered
// again on demand. Both share one cap in lines and in bytes, and no line is
// held twice. Marks tie lines of the ring to places in the history, so that
// what the ring drops can be read again.

// HistPos is a place in the history of a session: Row rows into the rendering
// of the records from the position Off on. Off is the session's own ordering
// of its records, not necessarily a byte offset: positions are positive and
// increase, and the distance between two of them means nothing. Off 0 with
// Row 0 is the start of the history.
type HistPos struct {
	Off int64
	Row int
}

// PageLine is a rendered line of history; User marks the rows of a user
// message, which are drawn shaded.
type PageLine struct {
	Text string
	User bool
}

// HistoryPage is the rendering of the history from Start to End.
type HistoryPage struct {
	Start, End HistPos
	Lines      []PageLine
}

// Directions of a HistoryNeed.
const (
	HistoryOlder = -1 // the page that ends at At
	HistoryFirst = 0  // the first page of the history, up to Limit at most
	HistoryNewer = 1  // the page from At on, up to Limit at most
)

// HistoryNeed asks for a page of history. Gen tells a page asked for before
// the transcript was reset or the window resized from a current one.
type HistoryNeed struct {
	Gen       int
	Dir       int
	At, Limit HistPos
}

// MaxPageLines and MaxPageBytes bound a page of history, its bytes as
// PageLineBytes counts them. A page over half the transcript's cap in lines
// or bytes is refused and not asked for again.
const (
	MaxPageLines = 400
	MaxPageBytes = MaxTranscriptBytes / 4
)

// PageLineBytes is how many bytes of the cap l takes once stored.
func PageLineBytes(l PageLine) int {
	_, _, n := pageLines([]PageLine{l})
	return n
}

type mark struct {
	seq int
	pos HistPos
}

type olderPage struct {
	start, end HistPos
	n, bytes   int
}

func (p HistPos) floor() bool { return p.Off <= 0 && p.Row == 0 }

func (t *Transcript) oend() int { return t.obase + len(t.olines) }

// head is the place in the log the first line of the ring was rendered
// from, and false when the ring is not tied to a log.
func (t *Transcript) head() (HistPos, bool) {
	if len(t.marks) == 0 {
		return HistPos{}, false
	}
	m := t.marks[0]
	p := m.pos
	if m.seq < t.base {
		p.Row += t.base - m.seq
	}
	return p, true
}

// connected reports whether the older window ends where the ring starts,
// so that its lines are numbered right before the ring's.
func (t *Transcript) connected() bool {
	if len(t.opages) == 0 {
		return false
	}
	h, ok := t.head()
	return ok && t.opages[len(t.opages)-1].end == h
}

func (t *Transcript) inOlder(seq int) bool {
	return len(t.olines) > 0 && seq >= t.obase && seq < t.oend()
}

func (t *Transcript) valid(seq int) bool {
	return t.inOlder(seq) || seq >= t.base && seq < t.end()
}

// segment is the range of sequence numbers that are contiguous around seq:
// the older window and the ring together when they connect, else either.
func (t *Transcript) segment(seq int) (lo, hi int) {
	conn := t.connected()
	if t.inOlder(seq) || len(t.olines) > 0 && seq < t.obase {
		if conn {
			return t.obase, t.end()
		}
		return t.obase, t.oend()
	}
	if conn && len(t.olines) > 0 {
		return t.obase, t.end()
	}
	return t.base, t.end()
}

func (t *Transcript) viewInOlder() bool {
	return !t.follow && t.inOlder(t.top)
}

// clampTop is the top position moved onto a line held, preferring the
// older window when it lies there or above.
func (t *Transcript) clampTop() int {
	seq := t.top
	if len(t.olines) > 0 && seq < t.oend() {
		return max(seq, t.obase)
	}
	if end := t.end(); end > t.base {
		return min(max(seq, t.base), end-1)
	}
	if len(t.olines) > 0 {
		return t.oend() - 1
	}
	return t.base
}

// overCap reports whether adding extra bytes in one more line would exceed
// the cap the ring and the older window share.
func (t *Transcript) overCap(lines, extra int) bool {
	return t.r.n+len(t.olines)+lines > t.r.maxLines || t.r.bytes+t.obytes+extra > t.r.maxBytes
}

// pushLine appends a stored line to the ring. To stay within the cap it
// drops the older window while the view is not on it, else the oldest
// lines of the ring.
func (t *Transcript) pushLine(s string, meta uint16) {
	for t.overCap(1, len(s)) {
		if len(t.opages) > 0 && (!t.viewInOlder() || t.r.n == 0) {
			t.dropOlderPage(false)
			continue
		}
		if t.r.n == 0 {
			break
		}
		t.dropHead()
	}
	t.base += t.r.push(s, meta)
	t.dropMarks()
}

// dropHead drops the oldest line of the ring and the rest of the lines of
// the same mark, when a newer mark follows, so that the ring starts where
// the log can be read on.
func (t *Transcript) dropHead() {
	t.r.dropOldest()
	t.base++
	if len(t.marks) >= 2 {
		for next := t.marks[1].seq; t.base < next && t.r.n > 0; t.base++ {
			t.r.dropOldest()
		}
	}
	t.dropMarks()
}

func (t *Transcript) dropMarks() {
	i := 0
	for i+1 < len(t.marks) && t.marks[i+1].seq <= t.base {
		i++
	}
	if i > 0 {
		t.marks = append(t.marks[:0], t.marks[i:]...)
	}
}

// mark ties the line seq and the lines after it to pos in the log.
func (t *Transcript) mark(seq int, pos HistPos) {
	if n := len(t.marks); n > 0 {
		switch last := t.marks[n-1].seq; {
		case seq < last:
			return
		case seq == last:
			t.marks[n-1].pos = pos
			return
		}
	}
	if seq < t.base {
		// The lines from seq up to the ring are dropped: count their rows.
		pos.Row += t.base - seq
		seq = t.base
	}
	t.marks = append(t.marks, mark{seq: seq, pos: pos})
	t.dropMarks()
}

// pageLines turns rendered lines into stored lines and their metadata.
func pageLines(lines []PageLine) (out []string, meta []uint16, bytes int) {
	for _, l := range lines {
		var flags uint16
		if l.User {
			flags = metaUser
		}
		for _, part := range strings.Split(l.Text, "\n") {
			clean, m := parseMarks(part)
			s := storedLine(clean)
			out = append(out, s)
			meta = append(meta, m|flags)
			bytes += len(s)
		}
	}
	return out, meta, bytes
}

// insertPage adds a page to the older window, before the others when front
// is set. The numbers of the lines already held stay.
func (t *Transcript) insertPage(p HistoryPage, lines []string, meta []uint16, bytes int, front bool) {
	pg := olderPage{start: p.Start, end: p.End, n: len(lines), bytes: bytes}
	if front {
		t.olines = append(lines, t.olines...)
		t.ometa = append(meta, t.ometa...)
		t.opages = append([]olderPage{pg}, t.opages...)
		t.obase -= len(lines)
	} else {
		if len(t.opages) == 0 {
			t.obase = t.base - 1 - len(lines)
		}
		t.olines = append(t.olines, lines...)
		t.ometa = append(t.ometa, meta...)
		t.opages = append(t.opages, pg)
	}
	t.obytes += bytes
}

// dropOlderPage drops the newest page of the older window, or the oldest
// when oldest is set.
func (t *Transcript) dropOlderPage(newest bool) {
	if len(t.opages) == 0 {
		return
	}
	if newest {
		pg := t.opages[len(t.opages)-1]
		t.opages = t.opages[:len(t.opages)-1]
		k := len(t.olines) - pg.n
		clear(t.olines[k:])
		clear(t.ometa[k:])
		t.olines, t.ometa = t.olines[:k], t.ometa[:k]
		t.obytes -= pg.bytes
	} else {
		pg := t.opages[0]
		t.opages = append(t.opages[:0], t.opages[1:]...)
		k := copy(t.olines, t.olines[pg.n:])
		copy(t.ometa, t.ometa[pg.n:])
		clear(t.olines[k:])
		clear(t.ometa[k:])
		t.olines, t.ometa = t.olines[:k], t.ometa[:k]
		t.obytes -= pg.bytes
		t.obase += pg.n
		if !t.follow && t.top < t.obase && t.top >= t.obase-pg.n {
			t.top, t.topSub = t.obase, 0
		}
	}
	if len(t.opages) == 0 {
		t.olines, t.ometa, t.obytes = nil, nil, 0
	}
	t.renumber()
}

func (t *Transcript) dropOlder() {
	for len(t.opages) > 0 {
		t.dropOlderPage(true)
	}
}

// renumber numbers the older window right before the ring when they
// connect, and before a gap otherwise, moving the view with its lines.
func (t *Transcript) renumber() {
	t.oversion++
	if len(t.olines) == 0 {
		if !t.follow && t.top < t.base {
			t.top, t.topSub = t.base, 0
		}
		t.obase = t.base
		return
	}
	if !t.follow && t.top >= t.oend() && t.top < t.base {
		// The lines under the view were dropped: show the first after them.
		t.top, t.topSub = t.base, 0
	}
	want := t.obase
	switch {
	case t.connected():
		want = t.base - len(t.olines)
	case t.oend() >= t.base:
		want = t.base - 1 - len(t.olines)
	}
	if delta := want - t.obase; delta != 0 {
		if t.inOlder(t.top) {
			t.top += delta
		}
		t.obase = want
	}
}

// addPage puts a page asked for by n into the older window and reports
// whether it still fitted: it must continue the window, or the ring when
// it ends where the ring starts, or be the first page.
func (t *Transcript) addPage(p HistoryPage, n HistoryNeed) bool { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if n.Gen != t.gen || len(t.marks) == 0 || t.refused != nil && n == *t.refused {
		return false
	}
	lines, meta, bytes := pageLines(p.Lines)
	if 2*len(lines) > t.r.maxLines || 2*bytes > t.r.maxBytes {
		// It would not fit beside the ring, and asking again gets it again.
		t.refused = &n
		return false
	}
	switch n.Dir {
	case HistoryOlder:
		h, _ := t.head()
		switch {
		case len(t.opages) > 0 && t.opages[0].start == n.At && p.End == n.At:
			t.insertPage(p, lines, meta, bytes, true)
		case h == n.At && p.End == n.At:
			t.dropOlder()
			t.insertPage(p, lines, meta, bytes, false)
		default:
			return false
		}
	case HistoryNewer:
		if len(t.opages) == 0 || t.opages[len(t.opages)-1].end != n.At || p.Start != n.At {
			return false
		}
		t.insertPage(p, lines, meta, bytes, false)
	case HistoryFirst:
		t.dropOlder()
		t.insertPage(p, lines, meta, bytes, false)
		t.wantFirst = false
	default:
		return false
	}
	t.renumber()
	// The older window takes at most half the cap; pages far from where
	// the page was added go first.
	for len(t.opages) > 1 && (2*len(t.olines) > t.r.maxLines || 2*t.obytes > t.r.maxBytes) {
		newest := n.Dir != HistoryNewer
		if t.viewOnPage(newest) {
			break
		}
		t.dropOlderPage(newest)
	}
	for t.r.n > 0 && t.overCap(0, 0) {
		if n.Dir == HistoryOlder && !t.follow && t.top >= t.base && t.connected() && t.headFits() {
			// The view is on the ring, and the window ends where it
			// starts: the lines up to the view move to the window, and
			// the lines after it go instead.
			t.keepHead()
			continue
		}
		t.dropHead()
		t.renumber()
	}
	// The window took at most half the cap, so this runs only when the view
	// kept it larger; the side away from the view goes.
	for len(t.opages) > 1 && t.overCap(0, 0) {
		newest := !t.viewOnPage(true)
		if t.viewOnPage(newest) {
			break
		}
		t.dropOlderPage(newest)
	}
	if n.Dir == HistoryFirst {
		t.follow, t.top, t.topSub = false, t.obase, 0
		if len(t.olines) == 0 {
			t.top = t.base
		}
	}
	return true
}

// headLen is how many lines dropHead drops.
func (t *Transcript) headLen() int {
	k := 1
	if len(t.marks) >= 2 {
		k = max(k, t.marks[1].seq-t.base)
	}
	return min(k, t.r.n)
}

// headFits reports whether the lines dropHead drops fit the older window
// within half the cap.
func (t *Transcript) headFits() bool {
	k, b := t.headLen(), 0
	for i := range k {
		b += len(t.r.at(i))
	}
	return 2*(len(t.olines)+k) <= t.r.maxLines && 2*(t.obytes+b) <= t.r.maxBytes
}

// keepHead moves the lines dropHead drops to the end of the older window,
// which ends where they start, as a page of their own. Their numbers stay.
func (t *Transcript) keepHead() {
	start, _ := t.head()
	pg := olderPage{start: start, n: t.headLen()}
	for range pg.n {
		s := t.r.at(0)
		t.olines = append(t.olines, s)
		t.ometa = append(t.ometa, t.r.metaAt(0))
		pg.bytes += len(s)
		t.r.dropOldest()
		t.base++
	}
	t.dropMarks()
	pg.end, _ = t.head()
	t.opages = append(t.opages, pg)
	t.obytes += pg.bytes
	t.renumber()
}

// viewOnPage reports whether the view is on the newest page of the older
// window, or on the oldest when newest is false.
func (t *Transcript) viewOnPage(newest bool) bool {
	if !t.viewInOlder() {
		return false
	}
	if newest {
		return t.top >= t.oend()-t.opages[len(t.opages)-1].n
	}
	return t.top < t.obase+t.opages[0].n
}

// oldestPos is where the oldest line held was rendered from.
func (t *Transcript) oldestPos() (HistPos, bool) {
	if len(t.opages) > 0 {
		return t.opages[0].start, true
	}
	return t.head()
}

// need is the page the view at w by h cells wants next, if any: the one
// before the lines held when the view is within a screen of their start,
// the one after the older window when it is within a screen of its end and
// the window does not reach the ring, or the first after ScrollTop.
func (t *Transcript) need(w, h int) (HistoryNeed, bool) {
	n, ok := t.wanted(w, h)
	if ok && t.refused != nil && n == *t.refused {
		return HistoryNeed{}, false
	}
	return n, ok
}

// shown counts the lines the view shows from from up to to, stopping at
// limit, so that lines it hides do not stand in for history to load.
func (t *Transcript) shown(from, to, limit int) int {
	return min(limit, t.shownIn(from, to))
}

func (t *Transcript) wanted(w, h int) (HistoryNeed, bool) {
	head, ok := t.head()
	if !ok || h <= 0 {
		return HistoryNeed{}, false
	}
	if t.wantFirst {
		if p, _ := t.oldestPos(); p.floor() {
			t.wantFirst = false
			t.follow, t.top, t.topSub = false, t.base, 0
			if len(t.olines) > 0 {
				t.top = t.obase
			}
			return HistoryNeed{}, false
		}
		return HistoryNeed{Gen: t.gen, Dir: HistoryFirst, Limit: head}, true
	}
	if t.follow {
		return HistoryNeed{}, false
	}
	v := t.layout(w, h)
	if t.follow {
		return HistoryNeed{}, false
	}
	lo, hi := t.segment(v.topSeq)
	start := head
	if len(t.opages) > 0 && (t.connected() || t.inOlder(v.topSeq)) {
		start = t.opages[0].start
	}
	if t.shown(lo, v.topSeq, h) < h && !start.floor() {
		return HistoryNeed{Gen: t.gen, Dir: HistoryOlder, At: start}, true
	}
	if len(t.opages) > 0 && !t.connected() && t.inOlder(v.topSeq) && t.shown(v.lastSeq+1, hi, h) < h {
		return HistoryNeed{Gen: t.gen, Dir: HistoryNewer, At: t.opages[len(t.opages)-1].end, Limit: head}, true
	}
	return HistoryNeed{}, false
}
