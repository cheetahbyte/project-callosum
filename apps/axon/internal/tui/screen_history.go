package tui

// NextSeq is the number the next line committed to the transcript gets.
func (s *Screen) NextSeq() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tr.base + s.tr.r.n
}

// Mark ties the transcript line seq, and the lines after it up to the next
// mark, to pos in the session log, from which they can be rendered again
// once the transcript has dropped them. Marks are given in order; a mark
// before the last one is ignored.
func (s *Screen) Mark(seq int, pos HistPos) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tr.mark(seq, pos)
}

// CommitPage appends a page of history to the transcript, marked as
// rendered from p.Start.
func (s *Screen) CommitPage(p HistoryPage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tr.mark(s.tr.base+s.tr.r.n, p.Start)
	lines, meta, _ := pageLines(p.Lines)
	for i, l := range lines {
		s.tr.pushLine(l, meta[i])
	}
	s.dirty = true
}

// HistoryNeed is the page of history the view wants next, if any. It is
// computed for the viewport of the last frame.
func (s *Screen) HistoryNeed() (HistoryNeed, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.start || s.viewH == 0 {
		return HistoryNeed{}, false
	}
	return s.tr.need(s.innerW(), s.viewH)
}

// AddHistoryPage adds a page that n asked for and reports whether it still
// fitted the transcript. It drops the selection, since line numbers move.
func (s *Screen) AddHistoryPage(p HistoryPage, n HistoryNeed) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.tr.addPage(p, n) {
		return false
	}
	s.sel = nil
	s.dirty = true
	return true
}

// DropHistoryPages drops the older window, whose lines were rendered for
// another width, and makes the pages asked for so far stale. The ring
// stays.
func (s *Screen) DropHistoryPages() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tr.gen++
	s.tr.wantFirst = false
	if len(s.tr.opages) > 0 {
		s.tr.dropOlder()
		s.sel = nil
		s.dirty = true
	}
}
