package runtime

import (
	"sync"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

type EventKind string

const (
	EventProgress              EventKind = "progress"
	EventGuidance              EventKind = "guidance"
	EventMCPAttached           EventKind = "mcp_attached"
	EventMCPUnavailable        EventKind = "mcp_unavailable"
	EventSettings              EventKind = "settings"
	EventSkill                 EventKind = "skill"
	EventRecovered             EventKind = "recovered"
	EventRecoveryFailed        EventKind = "recovery_failed"
	EventCommandRecovered      EventKind = "command_recovered"
	EventAccepted              EventKind = "accepted"
	EventAssistantChatSettled  EventKind = "assistant_chat_settled"
	EventProjectSessionStarted EventKind = "project_session_started"
	EventProjectSessionEnded   EventKind = "project_session_ended"
	EventUnknownEffect         EventKind = "unknown_effect"
	EventUnconfirmed           EventKind = "unconfirmed"
	EventChildAccepted         EventKind = "child_accepted"
	EventChildSettled          EventKind = "child_settled"
	EventChildUnfinished       EventKind = "child_unfinished"
	EventSubtreeStopped        EventKind = "subtree_stopped"
	EventDraining              EventKind = "draining"
	EventDrained               EventKind = "drained"
)

type Event struct {
	Kind        EventKind
	RunID       string
	ParentRunID string

	SessionOutcome  inference.Outcome
	Project         string
	Progress        inference.Event
	Guidance        *Guidance
	MCP             *MCPAttachment
	Settings        *Settings
	Skill           *ActiveSkill
	Recovery        *Recovery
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

func (e Event) isActivity() bool {
	return e.Kind == EventProgress && e.Progress.Kind == inference.EventActivity
}

type Guidance struct {
	Path    string
	Loaded  bool
	Bytes   int64
	SHA256  string
	Skipped string
}

type Accepted struct {
	Workspace      string
	ConversationID string
	RunID          string
	HandoffOf      string
	RecordBytes    int
	SwitchedFrom   string
	SideOf         string
	SideKind       string
	FollowUpOf     string
	FollowsRunID   string
}

type Operation struct {
	RunID, OperationID, Tool string
}

type Child struct {
	Depth           int
	AllowDelegation bool
	Outcome         string
	Requests        int
	ParentTerminal  bool
}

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
