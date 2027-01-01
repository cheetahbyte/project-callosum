package tui

import (
	"slices"
	"sort"
	"strings"
)

const (
	// MaxTranscriptLines is the default line limit for the transcript.
	MaxTranscriptLines = 5000
	// MaxTranscriptBytes is the default byte limit for the transcript.
	MaxTranscriptBytes = 4 << 20
	maxLineBytes       = 64 << 10
)

// ring holds lines in a circular buffer capped in count and in bytes. The
// backing array grows only up to maxLines slots, and a dropped line's slot
// is cleared so that its text can be collected.
type ring struct {
	buf      []string
	meta     []uint16
	cnt      []viewCounts // the lines shown before each, counted since the ring began
	total    viewCounts
	head     int
	n        int
	bytes    int
	maxLines int
	maxBytes int
}

func (r *ring) at(i int) string { return r.buf[(r.head+i)%len(r.buf)] }

func (r *ring) metaAt(i int) uint16 { return r.meta[(r.head+i)%len(r.buf)] }

// shownBefore counts, for each view, the lines shown among the first i
// lines held. The counters wrap, so only differences are used.
func (r *ring) shownBefore(i int) viewCounts {
	if r.n == 0 {
		return viewCounts{}
	}
	at := r.total
	if i < r.n {
		at = r.cnt[(r.head+i)%len(r.buf)]
	}
	first := r.cnt[r.head]
	return viewCounts{at[0] - first[0], at[1] - first[1]}
}

func (r *ring) dropOldest() {
	r.bytes -= len(r.buf[r.head])
	r.buf[r.head] = ""
	r.head = (r.head + 1) % len(r.buf)
	r.n--
}

// push appends s and returns how many of the oldest lines it dropped.
func (r *ring) push(s string, meta uint16) (dropped int) {
	for r.n > 0 && (r.n >= r.maxLines || r.bytes+len(s) > r.maxBytes) {
		r.dropOldest()
		dropped++
	}
	if r.n == len(r.buf) {
		size := min(max(64, 2*len(r.buf)), r.maxLines)
		grown, grownMeta, grownCnt := make([]string, size), make([]uint16, size), make([]viewCounts, size)
		for i := 0; i < r.n; i++ {
			j := (r.head + i) % len(r.buf)
			grown[i], grownMeta[i], grownCnt[i] = r.buf[j], r.meta[j], r.cnt[j]
		}
		r.buf, r.meta, r.cnt, r.head = grown, grownMeta, grownCnt, 0
	}
	slot := (r.head + r.n) % len(r.buf)
	r.buf[slot], r.meta[slot], r.cnt[slot] = s, meta, r.total
	r.total = r.total.add(meta)
	r.n++
	r.bytes += len(s)
	return dropped
}

func (r *ring) reset() {
	r.buf, r.meta, r.cnt, r.head, r.n, r.bytes = nil, nil, nil, 0, 0, 0
}

// viewCounts counts lines shown in the quiet view, then in the detailed
// one. An index of them per line lets a frame step over hidden lines and
// count the lines below it without visiting them.
type viewCounts [2]uint32

// add counts a line with meta.
func (c viewCounts) add(meta uint16) viewCounts {
	if meta&metaDetail == 0 {
		c[0]++
	}
	if meta&metaQuiet == 0 {
		c[1]++
	}
	return c
}

// countLines is the index of meta: the lines shown before each, and all of
// them last.
func countLines(meta []uint16) []viewCounts {
	cnt := make([]viewCounts, len(meta)+1)
	for i, m := range meta {
		cnt[i+1] = cnt[i].add(m)
	}
	return cnt
}

// Transcript is the output of the session as rendered lines in a bounded
// ring, the unfinished tail of the current reply after them, and the scroll
// position. Lines are never rendered again: a line wider than the viewport
// is cut into rows when it is shown. A line's sequence number counts from
// the first line ever appended, so a position survives dropped lines.
type Transcript struct {
	r         ring
	base      int
	tail      []string
	tailMeta  []uint16
	tailCnt   []viewCounts // countLines of tailMeta
	follow    bool
	top       int
	topSub    int
	hold      bool
	userShade string
	detail    bool // show the lines of the detailed view, not the quiet one

	followIfFits bool // this scroll can follow if its first layout reaches the end

	// The older window: lines numbered from obase, in pages of the log.
	olines    []string
	ometa     []uint16
	ocnt      []viewCounts // countLines of ometa, as of ocntFor
	ocntFor   int
	opages    []olderPage
	obytes    int
	obase     int
	oversion  int // counts changes to the older window's lines or numbers
	marks     []mark
	gen       int          // counts resets and resizes, which make pages asked for stale
	wantFirst bool         // ScrollTop asked for the first page of the log
	refused   *HistoryNeed // a need whose page was too large to hold
}

// NewTranscript returns an empty transcript with the given line and byte limits.
func NewTranscript(maxLines, maxBytes int) *Transcript {
	return &Transcript{r: ring{maxLines: max(1, maxLines), maxBytes: max(1, maxBytes)}, follow: true}
}

// Len is the number of lines held, without the tail, and Bytes their
// size, the older window included.
func (t *Transcript) Len() int { return t.r.n + len(t.olines) }

// Bytes returns the size of the stored lines, including the older window but excluding the tail.
func (t *Transcript) Bytes() int { return t.r.bytes + t.obytes }

// Reset drops every line and returns to following the end.
func (t *Transcript) Reset() {
	t.r.reset()
	t.tail, t.tailMeta, t.tailCnt, t.follow, t.top, t.topSub, t.base = nil, nil, nil, true, 0, 0, 0
	t.ocnt = nil
	t.olines, t.ometa, t.opages, t.obytes, t.obase, t.marks = nil, nil, nil, 0, 0, nil
	t.oversion++
	t.gen++
	t.wantFirst, t.followIfFits = false, false
}

// storedLine makes line safe to draw and removes the spaces that pad a
// shaded row to the full width, which a terminal fills with an erase.
func storedLine(line string) string {
	if len(line) > maxLineBytes {
		cut := maxLineBytes
		for cut > 0 && !isRuneStart(line[cut]) {
			cut--
		}
		line = line[:cut] + "…"
	}
	line = safeLine(line)
	if body, ok := strings.CutSuffix(line, styleReset); ok {
		return strings.TrimRight(body, " ") + styleReset
	}
	return strings.TrimRight(line, " ")
}

func isRuneStart(b byte) bool { return b&0xc0 != 0x80 }

// Append adds lines at the end. Each may contain newlines.
func (t *Transcript) Append(lines ...string) {
	t.append(0, lines)
}

func (t *Transcript) append(flags uint16, lines []string) {
	for _, l := range lines {
		for _, part := range strings.Split(l, "\n") {
			clean, meta := parseMarks(part)
			t.pushLine(storedLine(clean), meta|flags)
		}
	}
}

// SetTail replaces the unfinished lines after the last one and reports
// whether they changed.
func (t *Transcript) SetTail(lines []string) bool {
	tail := make([]string, 0, len(lines))
	tailMeta := make([]uint16, 0, len(lines))
	for _, l := range lines {
		if !strings.ContainsRune(l, '\n') {
			clean, meta := parseMarks(l)
			tail = append(tail, storedLine(clean))
			tailMeta = append(tailMeta, meta)
			continue
		}
		for _, part := range strings.Split(l, "\n") {
			clean, meta := parseMarks(part)
			tail = append(tail, storedLine(clean))
			tailMeta = append(tailMeta, meta)
		}
	}
	if len(tail) == len(t.tail) {
		same := true
		for i := range tail {
			if tail[i] != t.tail[i] || tailMeta[i] != t.tailMeta[i] {
				same = false
				break
			}
		}
		if same {
			return false
		}
	}
	t.tail, t.tailMeta, t.tailCnt = tail, tailMeta, countLines(tailMeta)
	return true
}

func (t *Transcript) end() int { return t.base + t.r.n + len(t.tail) }

func (t *Transcript) lineAt(seq int) string {
	if seq < t.base {
		return t.olines[seq-t.obase]
	}
	if i := seq - t.base; i < t.r.n {
		return t.r.at(i)
	}
	return t.tail[seq-t.base-t.r.n]
}

func (t *Transcript) metaAt(seq int) uint16 {
	if seq < t.base {
		return t.ometa[seq-t.obase]
	}
	if i := seq - t.base; i < t.r.n {
		return t.r.metaAt(i)
	}
	return t.tailMeta[seq-t.base-t.r.n]
}

func (t *Transcript) paintedLineAt(seq int) string {
	line := t.lineAt(seq)
	if t.userShade != "" && t.metaAt(seq)&metaUser != 0 {
		return t.userShade + line
	}
	return line
}

func lineFits(line string, w int) bool {
	return len(line) <= w || displayWidth(line) <= w
}

func wrapLine(line string, w int) []string {
	if lineFits(line, w) {
		return []string{line}
	}
	rows, _ := splitRows(line, w)
	return rows
}

// Following reports whether the view sticks to the end.
func (t *Transcript) Following() bool { return t.follow }

type viewport struct {
	rows    []string
	topSeq  int
	topSub  int
	lastSeq int
	bottom  bool
}

// hidden reports whether the line seq belongs to the view not shown: a
// quiet line in the detailed view, a detailed line in the quiet one.
func (t *Transcript) hidden(seq int) bool {
	if t.detail {
		return t.metaAt(seq)&metaQuiet != 0
	}
	return t.metaAt(seq)&metaDetail != 0
}

// rowCount is the number of rows of the line seq w cells wide, none when
// it is hidden.
func (t *Transcript) rowCount(seq, w int) int {
	if t.hidden(seq) {
		return 0
	}
	return len(wrapLine(t.lineAt(seq), w))
}

// shownBefore is the number of lines the view shows before seq among
// those held, the older window first. It rises only at a line shown, so
// counting and finding shown lines take a lookup or a binary search.
func (t *Transcript) shownBefore(seq int) int {
	v := 0
	if t.detail {
		v = 1
	}
	n := 0
	if len(t.olines) > 0 {
		if t.ocntFor != t.oversion || len(t.ocnt) != len(t.olines)+1 {
			t.ocnt, t.ocntFor = countLines(t.ometa), t.oversion
		}
		if seq < t.oend() {
			return int(t.ocnt[max(0, seq-t.obase)][v])
		}
		n = int(t.ocnt[len(t.olines)][v])
	}
	if seq <= t.base {
		return n
	}
	i := seq - t.base
	if i <= t.r.n || len(t.tailCnt) == 0 {
		return n + int(t.r.shownBefore(min(i, t.r.n))[v])
	}
	n += int(t.r.shownBefore(t.r.n)[v])
	return n + int(t.tailCnt[min(i-t.r.n, len(t.tail))][v])
}

// shownIn is the number of lines shown from seq up to hi.
func (t *Transcript) shownIn(seq, hi int) int {
	if seq >= hi {
		return 0
	}
	return t.shownBefore(hi) - t.shownBefore(seq)
}

// nextShown is the first line shown from seq up to hi, or hi; prevShown
// the last one from seq down to lo, or lo-1. Both lie in one segment.
func (t *Transcript) nextShown(seq, hi int) int {
	if seq >= hi {
		return hi
	}
	if !t.hidden(seq) {
		return seq
	}
	k := t.shownBefore(seq)
	return seq + sort.Search(hi-seq, func(j int) bool { return t.shownBefore(seq+j+1) > k })
}

func (t *Transcript) prevShown(seq, lo int) int {
	if seq < lo {
		return lo - 1
	}
	if !t.hidden(seq) {
		return seq
	}
	k := t.shownBefore(seq + 1)
	if t.shownBefore(lo) == k {
		return lo - 1
	}
	return lo + sort.Search(seq-lo+1, func(j int) bool { return t.shownBefore(lo+j+1) >= k })
}

// Detail reports whether the detailed view is shown. SetDetail switches
// between it and the quiet view. The lines of both are held; switching
// only changes which of them are drawn, searched, and selected.
func (t *Transcript) Detail() bool { return t.detail }

// SetDetail selects the detailed view when on is true and the quiet view otherwise.
func (t *Transcript) SetDetail(on bool) {
	if t.detail != on {
		t.detail = on
		t.oversion++
	}
}

// below is the number of lines shown after the last row of v.
func (t *Transcript) below(v viewport) int {
	if v.bottom {
		return 0
	}
	return max(1, t.shownIn(v.lastSeq+1, t.end()))
}

// layout returns the rows of a viewport w cells wide and h rows high: the
// last rows when following, otherwise the rows from the top position on.
// Only the lines shown are wrapped. A scroll action can request follow
// when it reaches the end; later layout changes keep the established anchor.
func (t *Transcript) layout(w, h int) viewport { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	w, h = max(1, w), max(0, h)
	end := t.end()
	lo := t.base
	if t.connected() {
		lo = t.obase
	}
	if h == 0 || end == lo && (t.follow || len(t.olines) == 0) {
		return viewport{topSeq: t.base, bottom: true, lastSeq: end - 1}
	}
	if !t.follow {
		seq, sub := t.clampTop(), t.topSub
		slo, hi := t.segment(seq)
		// A top line the view hides gives way to the next line shown, or
		// the one before it at the end.
		if t.hidden(seq) {
			sub = 0
			if seq = t.nextShown(seq, hi); seq == hi {
				seq = t.prevShown(seq-1, slo)
			}
		}
		if seq >= slo {
			v := viewport{topSeq: seq, lastSeq: seq}
			full := true
			for ; seq < hi && len(v.rows) < h; seq = t.nextShown(seq+1, hi) {
				rows := wrapLine(t.paintedLineAt(seq), w)
				if seq == v.topSeq {
					sub = min(max(sub, 0), len(rows)-1)
					v.topSub = sub
					rows = rows[sub:]
				}
				take := min(len(rows), h-len(v.rows))
				v.rows = append(v.rows, rows[:take]...)
				v.lastSeq = seq
				full = take == len(rows)
			}
			v.bottom = hi == end && full && t.nextShown(v.lastSeq+1, end) == end
			follow := v.bottom && t.followIfFits
			t.followIfFits = false
			if !follow {
				return v
			}
		}
		t.follow = true
	}
	if end == lo {
		return viewport{topSeq: t.base, bottom: true, lastSeq: end - 1}
	}
	v := viewport{topSeq: end - 1, lastSeq: end - 1, bottom: true, rows: make([]string, 0, min(h, end-lo))}
	// Collect bottom-up in the final slice, without a temporary slice per line.
	for seq := t.prevShown(end-1, lo); seq >= lo && len(v.rows) < h; seq = t.prevShown(seq-1, lo) {
		line := t.paintedLineAt(seq)
		v.topSeq, v.topSub = seq, 0
		if lineFits(line, w) {
			v.rows = append(v.rows, line)
			continue
		}
		rows, _ := splitRows(line, w)
		v.topSub = max(0, len(rows)-(h-len(v.rows)))
		for i := len(rows) - 1; i >= v.topSub; i-- {
			v.rows = append(v.rows, rows[i])
		}
	}
	slices.Reverse(v.rows)
	if t.hold {
		t.follow, t.top, t.topSub = false, v.topSeq, v.topSub
	}
	return v
}

// View returns the rows of a viewport w cells wide and h rows high, and the
// number of lines below the last row. Fewer than h rows mean that the
// transcript is shorter than the viewport.
func (t *Transcript) View(w, h int) (rows []string, below int) {
	v := t.layout(w, h)
	return v.rows, t.below(v)
}

// Scroll moves the view by n rows, up when n is negative. Scrolling down to
// the end makes the view follow again.
func (t *Transcript) Scroll(n, w, h int) {
	if n == 0 || h <= 0 {
		return
	}
	v := t.layout(w, h)
	w = max(1, w)
	if !t.valid(v.topSeq) || t.hidden(v.topSeq) {
		return
	}
	// Down can resume following. Up from the live end stays following if
	// nothing scrolls out of view, as with a short transcript.
	t.followIfFits = n > 0 || t.follow
	t.top, t.topSub, t.follow = v.topSeq, v.topSub, false
	lo, end := t.segment(t.top)
	rows := wrapLine(t.lineAt(t.top), w)
	for ; n < 0; n++ {
		if t.topSub > 0 {
			t.topSub--
		} else if prev := t.prevShown(t.top-1, lo); prev >= lo {
			t.top = prev
			rows = wrapLine(t.lineAt(t.top), w)
			t.topSub = len(rows) - 1
		} else {
			n = -1
		}
	}
	for ; n > 0; n-- {
		if t.topSub+1 < len(rows) {
			t.topSub++
		} else if next := t.nextShown(t.top+1, end); next < end {
			t.top = next
			rows = wrapLine(t.lineAt(t.top), w)
			t.topSub = 0
		} else {
			n = 1
		}
	}
	t.layout(w, h)
}

// ScrollTop shows the oldest line held, and asks for the first page of the
// log when that is not it. ScrollBottom follows the end, and drops an older
// window that does not reach the ring.
func (t *Transcript) ScrollTop() {
	t.follow, t.followIfFits, t.top, t.topSub = false, true, t.base, 0
	if len(t.olines) > 0 && (t.connected() || t.opages[0].start.floor()) {
		t.top = t.obase
	}
	if p, ok := t.oldestPos(); ok && !p.floor() {
		t.wantFirst = true
	}
}

// ScrollBottom follows the end and drops an older window disconnected from the ring.
func (t *Transcript) ScrollBottom() {
	t.follow, t.followIfFits, t.wantFirst = true, false, false
	if len(t.opages) > 0 && !t.connected() {
		t.dropOlder()
	}
}
