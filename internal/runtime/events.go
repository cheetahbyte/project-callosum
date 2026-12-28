package runtime

import (
	"sync"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// EventKind names what an Event reports.
type EventKind string

// Event kinds.
const (
	// EventProgress is progress of a run (Progress). ParentRunID is set
	// for a delegated run, whose text is never emitted.
	EventProgress EventKind = "progress"
	// EventGuidance reports whether project guidance was loaded (Guidance).
	EventGuidance EventKind = "guidance"
	// EventMCPAttached reports a validated definition (MCP), before startup.
	EventMCPAttached EventKind = "mcp_attached"
	// EventSettings reports the model configuration of the run with the
	// source of each setting (Settings), once the run can start and before
	// it is accepted.
	EventSettings EventKind = "settings"
	// EventSkill reports a skill activated for this run (Skill), without
	// its text.
	EventSkill EventKind = "skill"
	// EventRecovered reports a dead earlier run recorded as interrupted or
	// stopped (Recovery). Nothing is ever resumed.
	EventRecovered EventKind = "recovered"
	// EventRecoveryFailed reports an earlier run that cannot be read
	// (RunID, Reason).
	EventRecoveryFailed EventKind = "recovery_failed"
	// EventCommandRecovered reports a scheduled command run whose owner
	// ended before settlement, recorded as interrupted or stopped with a
	// not-started or unknown launch (CommandRecovery). Nothing is re-armed,
	// launched or retried.
	EventCommandRecovered EventKind = "command_recovered"
	// EventAccepted reports the admitted turn (Accepted). Nothing was sent
	// before it.
	EventAccepted EventKind = "accepted"
	// EventAssistantChatSettled reports the final Result before handing off
	// to project work. AssistantChat still waits for the work and reports.
	EventAssistantChatSettled EventKind = "assistant_chat_settled"
	// EventProjectSessionStarted names an assignment accepted after a chat
	// turn. RunID is the source chat run; Accepted names the work session.
	EventProjectSessionStarted EventKind = "project_session_started"
	// EventProjectSessionEnded pairs an admitted session with its source chat
	// run. SessionOutcome describes the assignment, never the chat itself.
	EventProjectSessionEnded EventKind = "project_session_ended"
	// EventUnknownEffect reports an operation of an earlier run in this
	// conversation whose effect is unknown (Operation).
	EventUnknownEffect EventKind = "unknown_effect"
	// EventUnconfirmed reports an operation of this run whose settlement
	// could not be saved (Operation). It may have taken effect.
	EventUnconfirmed EventKind = "unconfirmed"
	// EventChildAccepted reports an admitted delegated run (Child).
	EventChildAccepted EventKind = "child_accepted"
	// EventChildSettled reports a delegated run's terminal record (Child).
	EventChildSettled EventKind = "child_settled"
	// EventChildUnfinished reports a delegated run whose terminal record
	// could not be saved (Child.Requests).
	EventChildUnfinished EventKind = "child_unfinished"
	// EventSubtreeStopped reports that the stop of the runs delegated
	// below RunID was recorded (Stopped).
	EventSubtreeStopped EventKind = "subtree_stopped"
	// EventDraining reports that the root completed with Result while
	// Outstanding descendants still work. The result is final.
	EventDraining EventKind = "draining"
	// EventDrained reports that those descendants settled; Interrupted
	// with Stopped when a cancellation stopped them first.
	EventDrained EventKind = "drained"
)

// Event is one typed notice of a Run. Only the fields its Kind names are
// set. No event holds tool arguments, results, file contents or guidance,
// except the previews a request opts in to (inference.Config.Activity).
type Event struct {
	Kind EventKind
	// RunID is the run the event concerns: empty for an ephemeral run's
	// progress and for guidance.
	RunID string
	// ParentRunID is set for events of a delegated run.
	ParentRunID string

	SessionOutcome inference.Outcome
	// Project names the project of an EventProjectSession* that an
	// assistant's main chat started; empty for a project chat.
	Project  string
	Progress inference.Event
	Guidance *Guidance
	MCP      *MCPAttachment
	Settings *Settings
	Skill    *ActiveSkill
	Recovery *Recovery
	// CommandRecovery is set for EventCommandRecovered.
	CommandRecovery *CommandRecovery
	Reason          string
	Accepted        *Accepted
	Operation       *Operation
	Child           *Child

	Result      *inference.Result
	Outstanding int
	Stopped     int
	Interrupted bool
}

// isActivity reports whether e is a preview the client opted in to. Work a
// chat started passes on only these besides its start and end.
func (e Event) isActivity() bool {
	return e.Kind == EventProgress && e.Progress.Kind == inference.EventActivity
}

// Guidance describes the project guidance of an agent run without its text.
type Guidance struct {
	Path    string
	Loaded  bool
	Bytes   int64
	SHA256  string
	Skipped string // why it was not loaded
}

// Accepted describes an admitted turn.
type Accepted struct {
	// Workspace is the canonical checkout that owns the conversation.
	Workspace      string
	ConversationID string
	RunID          string
	// HandoffOf and RecordBytes are set for a handoff. SwitchedFrom is the
	// source's model when the request named another one for the new
	// conversation.
	HandoffOf    string
	RecordBytes  int
	SwitchedFrom string
	// SideOf and SideKind are set for a side run of a live run.
	SideOf   string
	SideKind string
	// FollowUpOf is the conversation a message became a follow-up of,
	// because its run SideOf is still working.
	FollowUpOf string
	// FollowsRunID is the earlier run this one continues.
	FollowsRunID string
}

// Operation identifies a tool operation whose effect is unknown.
type Operation struct {
	RunID, OperationID, Tool string
}

// Child describes a delegated run in a delegation event.
type Child struct {
	Depth           int
	AllowDelegation bool
	Outcome         string
	Requests        int
	// ParentTerminal is true when the parent had already ended.
	ParentTerminal bool
}

// serialized returns an emitter that calls observe one event at a time.
func serialized(observe func(Event)) func(Event) {
	if observe == nil {
		return func(Event) {}
	}
	var mu sync.Mutex
	return func(e Event) {
		mu.Lock()
		defer mu.Unlock()
		observe(e)
	}
}
