// Package core defines types and interfaces shared by Axon packages.
package core

import "time"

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
}

type QueuedMessage struct {
	Text          string
	FollowUp      bool
	Display       string
	DisplayImages []Image
	RequestID     int64 // zero for input not correlated with a client request
}

type FileChange struct {
	Path              string
	Written           string
	Added, Removed    int
	LineCountsUnknown bool
}
