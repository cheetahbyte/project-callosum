package rpc

import (
	"slices"

	"github.com/cheetahbyte/axon/internal/session"
)

const errNoEntry = "No entry with that ID is in this session."

// historyEdge is an entry ID and its line, at an edge of the page last returned.
type historyEdge struct {
	id       string
	off, end int64
}

// historyEdges are the first and last entries of the page last returned. A
// client pages on from one of them, so that is one page of reading; another
// cursor is found by reading back from the end of the log. No ID index is
// kept: it would grow with the session.
type historyEdges [2]historyEdge

func (c *historyEdges) remember(entries []wireHistoryEntry) {
	if len(entries) == 0 {
		return
	}
	first, last := entries[0], entries[len(entries)-1]
	c[0] = historyEdge{first.ID, first.Off, first.End}
	c[1] = historyEdge{last.ID, last.Off, last.End}
}

// find returns the line of the entry whose ID is id, or false.
func (c *historyEdges) find(h *session.History, id string) (historyEdge, bool, error) {
	for _, e := range c {
		if e.id == id && e.end <= h.End() {
			return e, true, nil
		}
	}
	for pos := h.End(); pos > h.Start(); {
		page, start, err := h.Before(pos, maxHistoryBytes)
		if err != nil {
			return historyEdge{}, false, err
		}
		for i := len(page) - 1; i >= 0; i-- {
			if page[i].ID == id {
				return historyEdge{id, page[i].Off, page[i].End}, true, nil
			}
		}
		pos = start
	}
	return historyEdge{}, false, nil
}

// historyShown reports whether historyPage lists e. Every page boundary is
// shown, so a backward page that stops before the start of the log always
// holds a shown entry.
func historyShown(e session.HistoryEntry) bool {
	switch e.Kind {
	case session.KindMessage:
		return e.Message != nil
	case session.KindClient, session.KindCompaction, session.KindCheck:
		return true
	}
	return false
}

// historyRange reads one page: back from before when cursor is empty, else
// before or after the cursor entry, which the page excludes. start is the
// offset where the page begins; more reports entries beyond the page in its
// direction.
func (d *driver) historyRange(h *session.History, before int64, beforeID, afterID string, maxBytes int) (entries []session.HistoryEntry, start int64, more bool, p *protocolError) {
	if id := beforeID + afterID; id != "" {
		at, ok, err := d.currentEdges().find(h, id)
		if err != nil {
			return nil, 0, false, problem("operation_failed", err.Error())
		}
		if !ok {
			return nil, 0, false, problem("not_found", errNoEntry)
		}
		if afterID != "" {
			// A page of records history does not show would give the client no
			// cursor; skip it. Such a page ends before a boundary, which is shown.
			for from := at.end; ; {
				entries, next, err := h.From(from, h.End(), maxBytes)
				if err != nil {
					return nil, 0, false, problem("operation_failed", err.Error())
				}
				if next >= h.End() || slices.ContainsFunc(entries, historyShown) {
					return entries, from, next < h.End(), nil
				}
				from = next
			}
		}
		before = at.off
	}
	entries, start, err := h.Before(before, maxBytes)
	if err != nil {
		return nil, 0, false, problem("operation_failed", err.Error())
	}
	return entries, start, start > h.Start(), nil
}
