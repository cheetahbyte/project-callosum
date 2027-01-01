package tui

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxMatches        = 10000
	searchPrompt      = "search: "
	searchCaret       = "▏"
	searchOther       = styleSelected
	searchCurrent     = "\x1b[30;43m"
	searchHintNext    = "enter next · shift+enter prev · esc close"
	searchHintClose   = "esc close"
	searchRevealShare = 3
)

// match is a hit at a byte offset in the visible text of the line with the
// sequence number seq.
type match struct {
	seq, off int
}

// Search finds a query in the lines of a Transcript. Matches are kept in
// order of position. The committed lines are scanned once, and later calls to
// sync scan only what was appended since; the unfinished tail is scanned
// every time.
type Search struct {
	query   string
	needle  string
	fold    bool
	matches []match
	cur     int
	capped  bool
	scanned int
	nDone   int

	anchored  bool
	anchor    int
	anchorTop [2]int

	oversion int // of the transcript's older window when last scanned
}

func newSearch() *Search { return &Search{} }

// plainText is line without its SGR and hyperlink sequences. A line of the transcript has
// no other control characters, so this is what scan yields as text.
func plainText(line string) string {
	if strings.IndexByte(line, 0x1b) < 0 {
		return line
	}
	var b strings.Builder
	for len(line) > 0 {
		i := strings.IndexByte(line, 0x1b)
		if i < 0 {
			b.WriteString(line)
			break
		}
		b.WriteString(line[:i])
		line = line[i:]
		if n := escLen(line); n > 0 {
			line = line[n:]
			continue
		}
		b.WriteString(`\x1b`)
		line = line[1:]
	}
	return b.String()
}

// smartCase returns the text to look for and whether the lines are lowered
// to match it: a query with an uppercase letter is matched exactly.
func smartCase(query string) (needle string, fold bool) {
	if strings.IndexFunc(query, unicode.IsUpper) >= 0 {
		return query, false
	}
	return strings.ToLower(query), true
}

// lineMatches returns the byte offsets of the non-overlapping occurrences of
// needle in text. A line whose lowercase form has another length is matched
// as it is, so that offsets stay valid.
func lineMatches(text, needle string, fold bool) []int {
	if needle == "" {
		return nil
	}
	if fold {
		if lower := strings.ToLower(text); len(lower) == len(text) {
			text = lower
		}
	}
	var offs []int
	for from := 0; from <= len(text)-len(needle); {
		i := strings.Index(text[from:], needle)
		if i < 0 {
			break
		}
		offs = append(offs, from+i)
		from += i + len(needle)
	}
	return offs
}

func (s *Search) setQuery(q string, t *Transcript) {
	s.query = q
	s.needle, s.fold = smartCase(q)
	s.rebuild(t)
}

func (s *Search) rebuild(t *Transcript) {
	s.matches, s.capped, s.nDone, s.scanned, s.cur = nil, false, 0, t.base, 0
	s.oversion = t.oversion
	for seq := t.obase; seq < t.oend() && !s.capped; seq++ {
		s.scanLine(t, seq)
	}
	s.nDone = len(s.matches)
	s.sync(t)
}

// scanLine adds the matches of the line seq, unless the view hides it.
func (s *Search) scanLine(t *Transcript, seq int) {
	if t.hidden(seq) {
		return
	}
	for _, off := range lineMatches(plainText(t.lineAt(seq)), s.needle, s.fold) {
		if len(s.matches) >= maxMatches {
			s.capped = true
			return
		}
		s.matches = append(s.matches, match{seq, off})
	}
}

// sync brings the matches up to date with t: lines dropped from the ring
// lose theirs, lines appended are scanned, and the tail is scanned again.
func (s *Search) sync(t *Transcript) {
	if s.needle == "" {
		s.matches, s.nDone, s.cur, s.capped = nil, 0, 0, false
		return
	}
	committed := t.base + t.r.n
	if s.scanned > committed || (s.capped && s.scanned < t.base) || s.oversion != t.oversion {
		s.rebuild(t)
		return
	}
	// Matches on lines the ring dropped go; those of the older window,
	// numbered below the ring's, stay.
	k0 := sort.Search(len(s.matches), func(i int) bool { return s.matches[i].seq >= t.oend() })
	if k := sort.Search(len(s.matches), func(i int) bool { return s.matches[i].seq >= t.base }); k > k0 {
		s.matches = slices.Delete(s.matches, k0, k)
		switch {
		case s.cur >= k:
			s.cur -= k - k0
		case s.cur >= k0:
			s.cur = k0
		}
		s.nDone = max(0, s.nDone-(k-k0))
	}
	s.scanned = max(s.scanned, t.base)
	s.matches = s.matches[:min(s.nDone, len(s.matches))]
	for ; s.scanned < committed && !s.capped; s.scanned++ {
		s.scanLine(t, s.scanned)
	}
	s.nDone = len(s.matches)
	for seq := committed; seq < t.end() && !s.capped; seq++ {
		s.scanLine(t, seq)
	}
	s.cur = min(max(s.cur, 0), max(0, len(s.matches)-1))
}

// initialMatch is the index of the last match on a line at or above
// bottomSeq, or of the newest match when every match is below. It is -1
// without matches.
func initialMatch(ms []match, bottomSeq int) int {
	if len(ms) == 0 {
		return -1
	}
	i := sort.Search(len(ms), func(i int) bool { return ms[i].seq > bottomSeq })
	if i == 0 {
		return len(ms) - 1
	}
	return i - 1
}

// stepIndex moves cur by dir within n matches and wraps around.
func stepIndex(cur, n, dir int) int {
	if n == 0 {
		return 0
	}
	return ((cur+dir)%n + n) % n
}

// countText is the position of the current match among the matches, counted
// from the top.
func (s *Search) countText() string {
	if len(s.matches) == 0 {
		return "0/0"
	}
	n := strconv.Itoa(len(s.matches))
	if s.capped {
		n += "+"
	}
	return strconv.Itoa(s.cur+1) + "/" + n
}

// spansFor returns the highlighted byte ranges on the line seq.
func (s *Search) spansFor(seq int) []hlSpan {
	i := sort.Search(len(s.matches), func(i int) bool { return s.matches[i].seq >= seq })
	var spans []hlSpan
	for ; i < len(s.matches) && s.matches[i].seq == seq; i++ {
		spans = append(spans, hlSpan{s.matches[i].off, s.matches[i].off + len(s.needle), i == s.cur})
	}
	return spans
}

type hlSpan struct {
	start, end int
	current    bool
}

// highlightLine marks the spans of the visible text of line, in bytes of
// plainText, with a highlight on top of the styles already there. After a
// span the styles written before it are written again, and a sequence inside
// a span is followed by the highlight again, so that neither side is lost.
func highlightLine(line string, spans []hlSpan) string { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	if len(spans) == 0 {
		return line
	}
	var b strings.Builder
	var active []string
	var open string
	lit, stale := false, false
	pos, si := 0, 0
	closeSpan := func() {
		if lit {
			b.WriteString(styleReset)
			for _, a := range active {
				b.WriteString(a)
			}
		}
		open, lit, stale = "", false, false
	}
	scan(line, func(t token) {
		if t.kind == tokEsc {
			b.WriteString(t.s)
			if isLinkSeq(t.s) {
				return
			}
			if t.s == styleReset {
				active = active[:0]
			} else {
				active = append(active, t.s)
			}
			stale = open != ""
			return
		}
		end := pos + len(t.s)
		for si < len(spans) && spans[si].end <= pos {
			si++
		}
		want := ""
		if si < len(spans) && spans[si].start < end {
			want = searchOther
			if spans[si].current {
				want = searchCurrent
			}
		}
		switch {
		case want != open:
			closeSpan()
			if want != "" {
				b.WriteString(want)
				open, lit = want, true
			}
		case stale:
			b.WriteString(open)
			lit = true
		}
		stale = false
		b.WriteString(t.s)
		pos = end
	})
	if lit {
		closeSpan()
	}
	return b.String()
}

// matchRow is the row, counted from the first of line cut at width cells,
// and the column where the text at byte offset off of its visible text is
// drawn.
func matchRow(line string, off, width int) (row, col int) {
	pos, curW := 0, 0
	found := false
	scan(line, func(t token) {
		if t.kind == tokEsc || found {
			return
		}
		if width > 0 && curW > 0 && curW+t.w > width {
			row++
			curW = 0
		}
		if off < pos+len(t.s) {
			col, found = curW, true
			return
		}
		curW += t.w
		pos += len(t.s)
	})
	return row, col
}

// viewRowOf is the index among the rows of v of row sub of the line seq, or
// -1 when it is not shown.
func (t *Transcript) viewRowOf(v viewport, seq, sub, w int) int {
	r := 0
	for s := v.topSeq; s <= v.lastSeq && r < len(v.rows); s = t.nextShown(s+1, v.lastSeq+1) {
		n := t.rowCount(s, w)
		first := 0
		if s == v.topSeq {
			first = v.topSub
		}
		if s == seq {
			if i := r + sub - first; sub >= first && i < len(v.rows) {
				return i
			}
			return -1
		}
		r += n - first
	}
	return -1
}

// reveal scrolls so that row sub of the line seq is shown, unless it is
// already: the row then lies a third of the way down the viewport.
func (t *Transcript) reveal(seq, sub, w, h int) {
	w = max(1, w)
	if h <= 0 || !t.valid(seq) {
		return
	}
	if t.viewRowOf(t.layout(w, h), seq, sub, w) >= 0 {
		return
	}
	t.top, t.topSub, t.follow = seq, sub, false
	t.Scroll(-(h / searchRevealShare), w, h)
}

// markedView is View with the matches of s, when not nil, and the selection
// sel, when not nil, marked on the rows shown.
func (t *Transcript) markedView(w, h int, s *Search, sel *selection) (rows []string, below int) {
	w = max(1, w)
	v := t.layout(w, h)
	r := 0
	for seq := v.topSeq; seq <= v.lastSeq && r < len(v.rows); seq = t.nextShown(seq+1, v.lastSeq+1) {
		line := t.paintedLineAt(seq)
		n := len(wrapLine(line, w))
		first := 0
		if seq == v.topSeq {
			first = v.topSub
		}
		marked := line
		if sel != nil {
			if span, ok := t.selectionSpan(seq, sel, w); ok {
				marked = highlightLine(marked, []hlSpan{span})
			}
		}
		if s != nil {
			if spans := s.spansFor(seq); len(spans) > 0 {
				marked = highlightLine(marked, spans)
			}
		}
		if marked != line {
			wrapped := wrapLine(marked, w)
			for i := first; i < n && r+i-first < len(v.rows); i++ {
				v.rows[r+i-first] = wrapped[i]
			}
		}
		r += n - first
	}
	return v.rows, t.below(v)
}

// searchBar is the row that replaces the hint row while searching: the query
// with a caret on the left, and the position among the matches and the keys
// on the right, which give way to the position alone and then to nothing.
func (s *Search) bar(width int) string {
	_, w := hintSpan(width)
	right := func(hint string) string {
		if hint == "" {
			return StyleDim + s.countText() + styleDimOff
		}
		return StyleDim + s.countText() + " · " + hint + styleDimOff
	}
	left := searchPrompt + s.queryTail(w-displayWidth(searchPrompt)-displayWidth(searchCaret)) + searchCaret
	for _, hint := range []string{searchHintNext, searchHintClose, ""} {
		r := right(hint)
		if displayWidth(left)+2+displayWidth(r) <= w {
			return HintRow(width, left, r)
		}
	}
	return HintRow(width, left, "")
}

// queryTail is the end of the query that fits in width cells, after an
// ellipsis when the start is cut.
func (s *Search) queryTail(width int) string {
	if displayWidth(s.query) <= width {
		return s.query
	}
	ts := tokens(s.query)
	w, i := 1, len(ts)
	for i > 0 && w+ts[i-1].w <= width {
		i--
		w += ts[i].w
	}
	var b strings.Builder
	b.WriteString("…")
	for _, t := range ts[i:] {
		b.WriteString(t.s)
	}
	return b.String()
}

// edit applies a key to the query and reports whether it changed.
func (s *Search) edit(k Key) (string, bool) {
	switch {
	case k.Paste != "":
		return s.query + cleanQuery(k.Paste), true
	case k.Name == "backspace":
		if s.query == "" {
			return s.query, false
		}
		ts := tokens(s.query)
		return strings.Join(tokenStrings(ts[:len(ts)-1]), ""), true
	case k.Name == "ctrl+u":
		return "", s.query != ""
	case k.Rune != 0 && k.Name == "" && !k.Alt:
		return s.query + cleanQuery(string(k.Rune)), true
	}
	return s.query, false
}

func tokenStrings(ts []token) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = t.s
	}
	return out
}

func cleanQuery(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}

func (in frameInput) view(w, h int) ([]string, int) {
	if (in.search != nil || in.sel != nil) && !in.start {
		return in.tr.markedView(w, h, in.search, in.sel)
	}
	return in.tr.View(w, h)
}

func (in frameInput) hintRow(w int, right string) string {
	if in.search != nil {
		return in.search.bar(w)
	}
	return HintRow(w, in.hintLeft, right)
}
