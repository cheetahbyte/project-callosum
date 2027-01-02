package terminalapi

import "github.com/cheetahbyte/axon/internal/core"

// StateResult is the session state when a terminal opens it or asks for it.
type StateResult struct {
	SessionID        string          `json:"session_id"`
	Cwd              string          `json:"cwd"`
	SessionCwd       string          `json:"session_cwd,omitempty"`
	Model            string          `json:"model"`
	Thinking         string          `json:"thinking"`
	Levels           []string        `json:"levels"`
	ReadOnly         bool            `json:"read_only"`
	Usage            core.Usage      `json:"usage"`
	Running          bool            `json:"running"`
	OperationID      *string         `json:"operation_id"`
	Interrupted      bool            `json:"interrupted"`
	Aborted          bool            `json:"aborted,omitempty"`
	Live             *LiveState      `json:"live,omitempty"`
	PendingQuestions []QuestionEvent `json:"pending_questions,omitempty"`
	ContextTokens    int             `json:"context_tokens,omitempty"`
	ContextWindow    int             `json:"context_window,omitempty"`
	ChecksFailing    bool            `json:"checks_failing,omitempty"`
	RunningJobs      int             `json:"running_jobs,omitempty"`
	RunningSubagents int             `json:"running_subagents,omitempty"`
	MCPEnabled       int             `json:"mcp_enabled,omitempty"`
	MCPConnected     int             `json:"mcp_connected,omitempty"`
	Agents           []HostedAgent   `json:"agents,omitempty"`
	// RuntimeUpdates is true when the host pushes runtime_changed; an older
	// host needs Agents and State to refresh that state.
	RuntimeUpdates bool   `json:"runtime_updates,omitempty"`
	HostVersion    string `json:"host_version,omitempty"`
}

// RuntimeState is the runtime_changed notification payload: a hub session's
// state that changes without a request. It replaces the same fields of the
// last StateResult.
type RuntimeState struct {
	Cwd           string
	SessionCwd    string
	Usage         core.Usage
	ContextTokens int
	ContextWindow int
	ChecksFailing bool
	RunningJobs   int
	MCPEnabled    int
	MCPConnected  int
	Agents        []HostedAgent
}

// Apply copies r into s.
func (r RuntimeState) Apply(s *StateResult) {
	s.Cwd, s.SessionCwd, s.Usage = r.Cwd, r.SessionCwd, r.Usage
	s.ContextTokens, s.ContextWindow, s.ChecksFailing = r.ContextTokens, r.ContextWindow, r.ChecksFailing
	s.RunningJobs, s.MCPEnabled, s.MCPConnected = r.RunningJobs, r.MCPEnabled, r.MCPConnected
	s.Agents, s.RunningSubagents = r.Agents, len(r.Agents)
}

// HelloResult is what a session tells a terminal that opens it.
type HelloResult struct {
	Version  int            `json:"version"`
	State    StateResult    `json:"state"`
	Warnings []string       `json:"warnings"`
	Commands []SlashCommand `json:"commands"`
	// Driver is set by a server that shares the session with another driver,
	// such as glia's control broker: "user" when this client may give
	// instructions, "bot" when it may only watch. Empty when control is not shared.
	Driver string `json:"driver"`
}

// LiveState is the in-flight reply snapshot in StateResult.Live.
type LiveState struct {
	Text     string `json:"text"`
	Thinking string `json:"thinking"`
}

// SlashCommand describes a completion. Name excludes the leading slash.
type SlashCommand struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind"` // builtin, template, or skill
	Args        string `json:"args"` // none, optional, or complete (leave the editor open)
}
