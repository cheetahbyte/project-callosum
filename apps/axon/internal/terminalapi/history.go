package terminalapi

import "github.com/cheetahbyte/axon/internal/core"

// HistoryRecord is one record of a session's history as the transcript shows
// it. At most one of Message, Check, and Compacted is set; a record with none
// shows nothing.
type HistoryRecord struct {
	// Pos is the record's place in the history: positive, stable, and greater
	// than that of every earlier record. Only the order of positions means
	// anything, not the distance between them.
	Pos int64
	// Boundary is true when a page may start at this record. What follows, up
	// to the next boundary, is rendered with it, such as the results of a
	// message's tool calls.
	Boundary bool

	Message   *core.Message
	Check     *core.CheckResult
	Compacted bool // the context was compacted here
}
