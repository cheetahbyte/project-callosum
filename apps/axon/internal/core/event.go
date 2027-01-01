// Package core defines types and interfaces shared by Axon packages.
package core

import (
	"encoding/json"
	"time"
)

// EventKind identifies the payload carried by an event.
type EventKind string

// Event kinds describe the updates emitted during a run.
const (
	EvRunStart   EventKind = "run_start"
	EvDelta      EventKind = "delta"
	EvAssistant  EventKind = "assistant"
	EvToolStart  EventKind = "tool_start"
	EvToolEnd    EventKind = "tool_end"
	EvRetry      EventKind = "retry"
	EvNotice     EventKind = "notice"
	EvRunEnd     EventKind = "run_end"
	EvCheckStart EventKind = "check_start"
	EvCheckEnd   EventKind = "check_end"
	EvRunRecord  EventKind = "run_record"
	EvDelivered  EventKind = "delivered"
)

// CheckResult is one run of the completion gate's check command, or of its
// plan step gate when Command is empty.
type CheckResult struct {
	Command, File string
	ExitCode      int
	Passed        bool
	TimedOut      bool
	Cancelled     bool
	Elapsed       time.Duration
	OpenSteps     []string
}

// Event reports activity during an agent run.
type Event struct {
	Record  *RunRecord // EvRunRecord
	Kind    EventKind
	Delta   Delta          // EvDelta
	Message *Message       // EvAssistant: the complete reply; EvToolEnd: the tool result
	Call    *Block         // EvToolStart, EvToolEnd
	Text    string         // EvRetry, EvNotice
	Err     error          // EvRunEnd, when the run failed
	Elapsed time.Duration  // EvToolEnd: how long the call ran, hooks included; zero when it did not run
	Parent  string         // EvToolStart, EvToolEnd: the id of the call this call is nested under, or ""
	Read    bool           // EvToolEnd: the call only reads, judged on the arguments it ran with
	Change  *FileChange    // EvToolEnd: verified file change, if reported by the tool
	Delay   time.Duration  // EvRetry: how long the agent waits before the next attempt
	Check   *CheckResult   // EvCheckStart: Command and File; EvCheckEnd: the result
	Queued  *QueuedMessage // EvDelivered: the user message just recorded
	// Offset is, for EvAssistant and EvDelivered, the byte offset of the
	// message's entry in the session log; 0 when it is not known.
	Offset int64
	// EntryID is, for EvDelivered, the durable entry ID when the input was
	// committed through its Reservation; empty otherwise.
	EntryID string
}

// Reservation holds a keyed input's durable submission slot until delivery.
// *session.Submission implements it; Cancel releases an undelivered input and
// is safe after delivery.
type Reservation interface{ Cancel() }

// QueuedMessage is a user message waiting for delivery: Text and Images for
// the model, Display and DisplayImages as the user typed and attached them.
type QueuedMessage struct {
	Text          string
	Images        []Block
	FollowUp      bool
	Display       string
	DisplayImages []Image
	RequestID     int64 // zero for input not correlated with a client request
	// PromotedFollowUp preserves the original kind when the agent clears FollowUp
	// to make a follow-up deliverable. The submitted kind is FollowUp || PromotedFollowUp.
	PromotedFollowUp bool
	// Reservation, when set, is committed instead of a plain append at
	// delivery. Whoever drops the input undelivered cancels it.
	Reservation Reservation
	// Metadata is the client's JSON, stored with the entry uninterpreted.
	Metadata json.RawMessage
	// Client, when set, makes this a client entry: Text and Images, possibly
	// empty, are what the model sees, and delivering it never calls for
	// another model request.
	Client *ClientEntry
}

// ClientEntry is the client's own kind and JSON data of an appended entry.
type ClientEntry struct {
	Kind string
	Data json.RawMessage
}

// Sink receives events emitted by an agent run.
type Sink interface{ Emit(Event) }
