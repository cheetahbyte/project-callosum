package hosted

import (
	"slices"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// eventLog is the observable state of one run: a bounded window of its most
// recent events for cursor replay, and the aggregate that a snapshot at the
// latest cursor needs. It is not safe for concurrent use; run.mu guards it.
//
// Appending is amortized O(1) and does no I/O, so the run's observer never
// waits on a client. Observers pull from the log with next.
type eventLog struct {
	maxEvents, maxBytes int

	// events[head:] is the retained window, oldest first. Its cursors are
	// consecutive and end at last.
	events []entry
	head   int
	bytes  int    // text bytes in the window
	last   uint64 // cursor of the latest event; 0 before the first

	diagnostics                                 []wire.Diagnostic
	finishes                                    []wire.Tool // the last maxFinishes finished operations
	handoffOf, switchedFrom, followsRunID       string
	recordBytes                                 int
	runID, conversation, upstream, model, state string
	workspace, ownerWorkspace, sideOf, sideKind string
	localOnly                                   bool
	saved, notOwned                             bool // see wire.Snapshot
	status                                      wire.Status
	text                                        strings.Builder // all text, not only the window
	result                                      *wire.Result
}

// maxFinishes bounds the finishes kept for handleOperations. Only one that is
// not saved yet matters there, and a run saves each before its next one.
const maxFinishes = 64

type entry struct {
	cursor uint64
	event  wire.Event
}

func newEventLog(maxEvents, maxBytes int) eventLog {
	return eventLog{maxEvents: maxEvents, maxBytes: maxBytes, status: wire.StatusActive}
}

// append records ev under the next cursor. An EventOutcome event ends the
// run. The window keeps at most maxEvents events and maxBytes of text, but
// always the newest event.
func (l *eventLog) append(ev wire.Event) {
	l.last++
	l.events = append(l.events, entry{cursor: l.last, event: ev})
	l.bytes += eventBytes(ev)
	switch ev.Kind {
	case wire.EventDiagnostic:
		l.diagnostics = append(l.diagnostics, *ev.Diagnostic)
		if len(l.diagnostics) > 64 {
			l.diagnostics = l.diagnostics[1:]
		}
	case wire.EventText:
		l.text.WriteString(ev.Text)
	case wire.EventTool:
		if ev.Tool.Phase == string(inference.ToolFinished) {
			l.finishes = append(l.finishes[max(0, len(l.finishes)-maxFinishes+1):], *ev.Tool)
		}
	case wire.EventState:
		l.state = ev.State
	case wire.EventOutcome:
		l.result = ev.Result
		l.status = wire.StatusEnded
	default:
	}
	for l.retained() > 1 && (l.retained() > l.maxEvents || l.bytes > l.maxBytes) {
		l.bytes -= eventBytes(l.events[l.head].event)
		l.events[l.head] = entry{}
		l.head++
	}
	// Compact once the dropped prefix is at least half the slice, so each
	// event is copied O(1) times on average and the backing array is reused.
	if l.head > 0 && 2*l.head >= len(l.events) {
		n := copy(l.events, l.events[l.head:])
		clear(l.events[n:])
		l.events = l.events[:n]
		l.head = 0
	}
}

func (l *eventLog) retained() int { return len(l.events) - l.head }

// oldest is the cursor of the oldest retained event, or last+1 when none is.
func (l *eventLog) oldest() uint64 {
	if l.retained() == 0 {
		return l.last + 1
	}
	return l.events[l.head].cursor
}

func (l *eventLog) snapshot() wire.Snapshot {
	return wire.Snapshot{
		RunID:       l.runID,
		Diagnostics: slices.Clone(l.diagnostics),
		Workspace:   l.workspace, OwnerWorkspace: l.ownerWorkspace, SideOf: l.sideOf, SideKind: l.sideKind,
		ConversationID: l.conversation,
		HandoffOf:      l.handoffOf, RecordBytes: l.recordBytes, SwitchedFrom: l.switchedFrom, FollowsRunID: l.followsRunID,
		Saved:    l.saved,
		NotOwned: l.notOwned,
		Cursor:   l.last,
		Status:   l.status,
		Upstream: l.upstream,
		Model:    l.model,
		State:    l.state,
		Text:     l.text.String(), // shares the builder's bytes, which later appends never modify
		Result:   l.result,
	}
}

// next returns the frames an observer that has applied everything up to
// pos should receive now, at most limit of them, and whether the last one
// reports the end of the run. hasPos is false for an observer that knows
// nothing yet.
//
// When event pos+1 is retained, next returns events from there in order.
// When pos is absent, older than the window or ahead of the log, it returns
// one snapshot at the latest cursor, which replaces whatever the observer
// knew. It returns nothing when the observer is up to date with a run that
// has not ended.
func (l *eventLog) next(pos uint64, hasPos bool, limit int) ([]wire.Frame, bool) {
	if hasPos && pos < l.last && pos+1 >= l.oldest() {
		// The window's cursors are consecutive, so the offset is below
		// retained() and fits in an int.
		start := l.head + int(pos+1-l.oldest()) //nolint:gosec // bounded by retained(), see above
		end := min(len(l.events), start+limit)
		frames := make([]wire.Frame, 0, end-start)
		ended := false
		for _, e := range l.events[start:end] {
			ev := e.event
			frames = append(frames, wire.Frame{Cursor: e.cursor, Event: &ev})
			ended = ev.Kind == wire.EventOutcome
		}
		return frames, ended
	}
	if hasPos && pos == l.last && l.status != wire.StatusEnded {
		return nil, false
	}
	s := l.snapshot()
	return []wire.Frame{{Cursor: s.Cursor, Snapshot: &s}}, s.Status == wire.StatusEnded
}
