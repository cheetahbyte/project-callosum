package tui

// Searching reports whether the search bar is open.
func (s *Screen) Searching() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.search != nil
}

// OpenSearch opens the search bar. The view stops following the end of the
// transcript until it is closed.
func (s *Screen) OpenSearch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.search != nil {
		return
	}
	s.search = newSearch()
	s.tr.hold = true
	if s.viewH > 0 {
		s.tr.layout(s.innerW(), s.viewH)
	}
	s.dirty = true
}

// CloseSearch closes the search bar and removes the highlights. The view
// stays where it is.
func (s *Screen) CloseSearch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.search == nil {
		return
	}
	s.search, s.tr.hold, s.dirty = nil, false, true
}

// SearchKey applies a key to the open search: text edits the query, Enter,
// Down, and Ctrl+N go to the next match toward the bottom, Shift+Enter, Up,
// and Ctrl+P to the previous one toward the top, both wrapping.
func (s *Screen) SearchKey(k Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sr := s.search
	if sr == nil {
		return
	}
	s.dirty = true
	switch k.Name {
	case "enter", "down", "ctrl+n":
		s.stepSearch(1)
	case "shift+enter", "up", "ctrl+p":
		s.stepSearch(-1)
	default:
		q, ok := sr.edit(k)
		if !ok {
			return
		}
		sr.setQuery(q, s.tr)
		if i := initialMatch(sr.matches, s.searchAnchor()); i >= 0 {
			sr.cur = i
			s.revealCurrent()
			s.pinAnchor(sr.anchor)
		}
	}
}

func (s *Screen) stepSearch(dir int) {
	sr := s.search
	sr.sync(s.tr)
	if len(sr.matches) == 0 {
		return
	}
	sr.cur = stepIndex(sr.cur, len(sr.matches), dir)
	s.revealCurrent()
	s.pinAnchor(sr.matches[sr.cur].seq)
}

// searchAnchor is the line that typing searches upward from: the bottom of
// the view when the search opened, or when the view was moved by anything
// but the search since, so that every prefix of a query lands on the same
// match.
func (s *Screen) searchAnchor() int {
	sr := s.search
	if s.viewH == 0 {
		return s.tr.end() - 1
	}
	v := s.tr.layout(s.innerW(), s.viewH)
	if !sr.anchored || sr.anchorTop != [2]int{v.topSeq, v.topSub} {
		sr.anchored, sr.anchor = true, v.lastSeq
	}
	return sr.anchor
}

func (s *Screen) pinAnchor(seq int) {
	sr := s.search
	if s.viewH == 0 {
		return
	}
	v := s.tr.layout(s.innerW(), s.viewH)
	sr.anchored, sr.anchor, sr.anchorTop = true, seq, [2]int{v.topSeq, v.topSub}
}

func (s *Screen) revealCurrent() {
	sr := s.search
	if s.start || s.viewH == 0 || sr.cur >= len(sr.matches) {
		return
	}
	m := sr.matches[sr.cur]
	sub, _ := matchRow(s.tr.lineAt(m.seq), m.off, s.innerW())
	s.tr.reveal(m.seq, sub, s.innerW(), s.viewH)
}

// innerW is the width of the transcript viewport; viewW is the window's.
func (s *Screen) innerW() int { return BoxWidth(s.viewW, false) }
