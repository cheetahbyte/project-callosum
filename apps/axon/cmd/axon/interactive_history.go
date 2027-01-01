package main

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// The transcript shows the session history as it happened, not the model's
// context, which compaction and collapse rewrite: a resumed session starts
// with the rendering of its last records, and older ones are read and
// rendered a page at a time as the view reaches them.

const (
	historyPageBytes = 32 << 10 // of history read for each step of a page
	historyTailBytes = 32 << 10 // of history read for each step of the first view
)

// unansweredCallText stands in for the result of a call that has none.
const unansweredCallText = "operation aborted"

// historyView is what rendering history needs, copied for the goroutine
// that loads a page.
type historyView struct {
	inner                     int
	highlight, mermaid, links bool
	images                    *tui.Images
	thinking                  bool
	maxRows, readBytes        int
	maxBytes                  int // of a page's rows, as the transcript stores them
}

// histRows is rendered history with the place each row came from.
type histRows struct {
	lines []tui.PageLine
	pos   []tui.HistPos
}

func (r *histRows) add(pos int64, row int, line string, user bool) {
	r.lines = append(r.lines, tui.PageLine{Text: line, User: user})
	r.pos = append(r.pos, tui.HistPos{Off: pos, Row: row})
}

// render renders records that start at a page boundary, or at the start of
// the history, and are whole up to the next boundary. A unit, the rows from one
// boundary to the next, does not depend on what came before it, so that a
// place within it holds however the history is read.
func (hv historyView) render(records []terminalapi.HistoryRecord, start int64) histRows { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var out histRows
	unit, row := start, 0
	calls := map[string]core.Block{}
	var order []string
	var group toolGroup
	emit := func(lines []string, user bool) {
		for _, l := range lines {
			for _, part := range strings.Split(l, "\n") {
				out.add(unit, row, part, user)
				row++
			}
		}
	}
	flushGroup := func() { emit(group.take(hv.inner-1, false), false) }
	closeUnit := func() {
		flushGroup()
		for _, id := range order {
			c, ok := calls[id]
			if !ok {
				continue
			}
			emit(hv.toolRows(c, callFailed, callResult{text: unansweredCallText, isError: true}), false)
		}
		clear(calls)
		order = order[:0]
	}
	for i := range records {
		rec := &records[i]
		if rec.Boundary && (i > 0 || row > 0) {
			closeUnit()
			unit, row = rec.Pos, 0
		} else if i == 0 {
			unit = rec.Pos
		}
		switch {
		case rec.Message != nil:
			m := rec.Message
			switch m.Role {
			case core.RoleUser:
				emit([]string{""}, false)
				emit(tui.UserBlockRefs(m.Text(), imageChips(m), hv.inner, "", nil), true)
			case core.RoleAssistant:
				hv.assistantRows(m, func(lines []string) {
					flushGroup()
					emit(lines, false)
				}, func(rows []string, continued bool) {
					group.addThinking(rows, continued)
					if group.thinkRows >= maxGroupThinkingRows {
						flushGroup()
					}
				}, calls, &order)
			case core.RoleTool:
				c, ok := calls[m.CallID]
				if !ok {
					c = core.Block{Type: core.BlockToolCall, CallID: m.CallID, Name: m.ToolName}
				}
				delete(calls, m.CallID)
				state := callOK
				if m.IsError {
					state = callFailed
				}
				r := callResult{text: m.Text(), isError: m.IsError}
				for _, b := range m.Blocks {
					r.image = r.image || b.Type == core.BlockImage
				}
				rows := hv.toolRows(c, state, r)[1:]
				if anchored(c.Name, m.IsError) {
					group.resolve(c.Name, retryKey(c.Name, c.Args))
					flushGroup()
					emit(append([]string{""}, rows...), false)
					continue
				}
				if group.full() {
					flushGroup()
				}
				group.add(groupCall{id: c.CallID, name: c.Name, key: retryKey(c.Name, c.Args), failed: m.IsError, rows: rows}, time.Time{}, time.Time{})
			}
		case rec.Compacted:
			emit([]string{"", tui.StyleDim + "Context compacted." + tui.StyleReset}, false)
		case rec.Check != nil:
			emit(checkLines(rec.Check, hv.inner-1, false), false)
		}
	}
	closeUnit()
	return out
}

func (hv historyView) assistantRows(m *core.Message, emit func([]string), think func([]string, bool), calls map[string]core.Block, order *[]string) {
	for _, b := range m.Blocks {
		switch b.Type {
		case core.BlockThinking:
			if !hv.thinking || strings.TrimSpace(b.Text) == "" {
				continue
			}
			for i, line := range strings.Split(strings.TrimRight(b.Text, "\n"), "\n") {
				think(thinkingRowsAt(line, i > 0, hv.inner), i > 0)
			}
		case core.BlockText:
			if strings.TrimSpace(b.Text) == "" {
				continue
			}
			md := tui.NewMarkdown(max(1, hv.inner))
			md.SetHighlight(hv.highlight)
			md.SetMermaid(hv.mermaid)
			md.SetMarks(true)
			md.SetLinks(hv.links)
			md.SetImages(hv.images)
			rows := append(md.Write(b.Text), md.Flush()...)
			for len(rows) > 0 && strings.TrimSpace(rows[len(rows)-1]) == "" {
				rows = rows[:len(rows)-1]
			}
			if isNarration(m, len(rows)) {
				rows = narrationRows(rows, hv.inner)
			}
			emit(append([]string{""}, rows...))
		case core.BlockImage:
			// Images are not rendered in the scrollback.
		case core.BlockToolCall:
			calls[b.CallID] = b
			*order = append(*order, b.CallID)
		}
	}
}

func (hv historyView) toolRows(c core.Block, state callState, r callResult) []string {
	w := hv.inner - 1
	suffix, result := callView(c.Name, c.Args, r, 0)
	rows := []string{"", tui.CallLink(c.CallID, quietToolHeader(state, c.Name, cleanLine(mainArgument(c.Name, c.Args)), w, suffix))}
	return append(rows, gutterRows(result, w, "")...)
}

func imageChips(m *core.Message) []string {
	var chips []string
	for _, b := range m.Blocks {
		if b.Type == core.BlockImage {
			chips = append(chips, (core.Image{}).Chip(len(chips)+1))
		}
	}
	return chips
}

// historySource is the history that pages are read from, oldest record
// first. Its positions are those of the records, which are only compared: a
// source may number them as it likes. Zero and below stand for the start.
type historySource interface {
	// Start is at or before the first record.
	Start() int64
	// End is after the last record, or math.MaxInt64 while it is not known.
	End() int64
	// Before returns the records before end, back to a page boundary or the
	// start, and the position they start at; that position is end when there
	// are none. maxBytes is about how much to read.
	Before(end int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error)
	// From returns the records from start on that are before limit, up to a
	// page boundary, and the position to read on from: that of the next
	// record, or limit or End, whichever is less, when none is left. maxBytes
	// is about how much to read.
	From(start, limit int64, maxBytes int) ([]terminalapi.HistoryRecord, int64, error)
}

func histOff(h historySource, p tui.HistPos) int64 {
	if p.Off <= 0 {
		return h.Start()
	}
	return p.Off
}

// firstFit is where the last rows of lines[from:to] that fit the page's
// byte budget start, and lastFit where the first such rows end. Either
// keeps at least one row, so that paging moves on.
func (hv historyView) firstFit(lines []tui.PageLine, from, to int) int {
	for n, end := 0, to; to > from; to-- {
		n += tui.PageLineBytes(lines[to-1])
		if n > hv.maxBytes && to < end {
			break
		}
	}
	return to
}

func (hv historyView) lastFit(lines []tui.PageLine, from, to int) int {
	for n, start := 0, from; from < to; from++ {
		n += tui.PageLineBytes(lines[from])
		if n > hv.maxBytes && from > start {
			break
		}
	}
	return from
}

// rowsFrom renders the history from off on until it has at least want rows or
// reaches limit.
func (hv historyView) rowsFrom(h historySource, off, limit int64, want int) (histRows, int64, error) {
	var all histRows
	for off < limit && len(all.lines) < want {
		records, end, err := h.From(off, limit, hv.readBytes)
		if err != nil {
			return all, off, err
		}
		if end <= off {
			break
		}
		r := hv.render(records, off)
		all.lines, all.pos = append(all.lines, r.lines...), append(all.pos, r.pos...)
		off = end
	}
	return all, off, nil
}

// page renders the page of history that n asks for.
func (hv historyView) page(h historySource, n tui.HistoryNeed) (tui.HistoryPage, error) {
	switch n.Dir {
	case tui.HistoryOlder:
		return hv.olderPage(h, n.At)
	case tui.HistoryFirst:
		n.At = tui.HistPos{}
	}
	return hv.newerPage(h, n.At, n.Limit)
}

// olderPage is the page that ends at at.
func (hv historyView) olderPage(h historySource, at tui.HistPos) (tui.HistoryPage, error) {
	p := tui.HistoryPage{End: at, Start: at}
	if at.Row > 0 {
		// Within the rows of one place: render from it up to the row.
		off := histOff(h, at)
		r, _, err := hv.rowsFrom(h, off, h.End(), at.Row)
		if err != nil {
			return p, err
		}
		k := min(at.Row, len(r.lines))
		from := hv.firstFit(r.lines, max(0, k-hv.maxRows), k)
		p.Lines = r.lines[from:k]
		p.Start = tui.HistPos{Off: at.Off, Row: from}
		if from < k {
			p.Start = r.pos[from]
			if from == 0 {
				p.Start = tui.HistPos{Off: at.Off}
			}
		}
		return p, nil
	}
	var all histRows
	end := histOff(h, at)
	start := end
	for len(all.lines) < hv.maxRows && start > h.Start() {
		records, s, err := h.Before(start, hv.readBytes)
		if err != nil {
			return p, err
		}
		if s >= start {
			break
		}
		r := hv.render(records, s)
		all.lines, all.pos = append(r.lines, all.lines...), append(r.pos, all.pos...)
		start = s
	}
	from := hv.firstFit(all.lines, max(0, len(all.lines)-hv.maxRows), len(all.lines))
	p.Lines = all.lines[from:]
	p.Start = tui.HistPos{Off: start}
	if start <= h.Start() {
		p.Start.Off = 0
	}
	if from > 0 {
		p.Start = all.pos[from]
	}
	return p, nil
}

// newerPage is the page from at on, up to limit.
func (hv historyView) newerPage(h historySource, at, limit tui.HistPos) (tui.HistoryPage, error) {
	p := tui.HistoryPage{Start: at, End: at}
	off, lim := histOff(h, at), min(histOff(h, limit), h.End())
	if limit.Off <= 0 && limit.Row == 0 {
		lim = h.Start()
	}
	r, end, err := hv.rowsFrom(h, off, lim, at.Row+hv.maxRows)
	if err != nil {
		return p, err
	}
	reached := end >= lim
	if reached && limit.Row > 0 && len(r.lines) < at.Row+hv.maxRows {
		more, _, err := hv.rowsFrom(h, lim, h.End(), limit.Row)
		if err != nil {
			return p, err
		}
		k := min(limit.Row, len(more.lines))
		r.lines, r.pos = append(r.lines, more.lines[:k]...), append(r.pos, more.pos[:k]...)
	}
	from := min(at.Row, len(r.lines))
	to := hv.lastFit(r.lines, from, min(len(r.lines), from+hv.maxRows))
	p.Lines = r.lines[from:to]
	switch {
	case to < len(r.lines):
		p.End = r.pos[to]
	case reached:
		p.End = limit
	default:
		p.End = tui.HistPos{Off: end}
	}
	return p, nil
}

// tailPage is the first view of a resumed session: the last rows, at least
// want of them, read in small steps so that a long history costs no more.
func (hv historyView) tailPage(h historySource, want int) (tui.HistoryPage, error) {
	hv.maxRows, hv.readBytes = want, historyTailBytes
	return hv.olderPage(h, tui.HistPos{Off: h.End()})
}

func (a *attachUI) historyView() historyView {
	a.images.SetDir(a.state.Cwd)
	return historyView{
		images:    a.images,
		inner:     a.inner(),
		highlight: a.mdHighlight,
		mermaid:   a.mdMermaid,
		links:     a.mdLinks,
		thinking:  a.showThinking,
		maxRows:   tui.MaxPageLines,
		readBytes: historyPageBytes,
		maxBytes:  tui.MaxPageBytes,
	}
}

// loadHistoryTail commits the last rows of the session, as much as fills
// the view twice, and ties the output that follows to the end of the history.
func (a *attachUI) loadHistoryTail() {
	hv, want := a.historyView(), 2*max(1, a.term.Height())
	a.histLoading = true
	a.doRPC(func(ctx context.Context) (func(), error) {
		h := a.client.History(ctx)
		p, err := hv.tailPage(h, want)
		return func() {
			a.histLoading = false
			if err != nil && a.target.callosum {
				a.notice(tui.StyleError, "Could not display Callosum history: "+cleanLine(err.Error()))
				a.drawAll()
				return
			}
			if err != nil || len(p.Lines) == 0 {
				return
			}
			a.screen.EndStart()
			a.screen.CommitPage(p)
			a.lastBlank = strings.TrimSpace(p.Lines[len(p.Lines)-1].Text) == ""
			a.notice(tui.StyleDim, cutWidth(cleanLine("Attached to session "+a.state.SessionID+"."), a.inner()-1))
			if h.End() < math.MaxInt64 {
				a.screen.Mark(a.screen.NextSeq(), tui.HistPos{Off: h.End()})
			}
			a.drawAll()
		}, nil
	})
}

// maybeLoadHistory starts loading the page the view wants, unless one is
// loading. A page whose read failed is not asked for again until the view
// wants another.
func (a *attachUI) maybeLoadHistory() {
	if a.histLoading {
		return
	}
	need, ok := a.screen.HistoryNeed()
	if !ok || a.histFailed != nil && *a.histFailed == need {
		return
	}
	a.histLoading, a.histFailed = true, nil
	hv := a.historyView()
	a.doRPC(func(ctx context.Context) (func(), error) {
		p, err := hv.page(a.client.History(ctx), need)
		return func() {
			a.histLoading = false
			if err != nil {
				a.histFailed = &need
				return
			}
			if a.screen.AddHistoryPage(p, need) {
				a.drawAll()
			}
		}, nil
	})
}

// markUser notes that the user message committed next starts a unit of the
// history, at the blank row above it when there is one, as history renders it.
func (a *attachUI) markUser() {
	seq := a.screen.NextSeq()
	if a.lastBlank && seq > 0 {
		seq--
	}
	a.userSeq = seq + 1
}

// markEntry ties the last user message committed, and the output after it,
// to its record at pos in the history, so that the transcript can render them
// again once it has dropped them.
func (a *attachUI) markEntry(pos int64) {
	if pos <= 0 || a.userSeq == 0 {
		return
	}
	a.screen.Mark(a.userSeq-1, tui.HistPos{Off: pos})
	a.userSeq = 0
}
