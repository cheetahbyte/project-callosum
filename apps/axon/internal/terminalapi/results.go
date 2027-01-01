package terminalapi

import (
	"github.com/cheetahbyte/axon/internal/agentinfo"
)

// ContextResult describes the host's current model context, not its transcript.
type ContextResult struct {
	Categories []ContextCategory `json:"categories"`
	Tokens     int               `json:"context_tokens"`
	Window     int               `json:"context_window"`
	LastUsage  *ContextUsage     `json:"last_usage,omitempty"`
}

// ContextCategory is an estimated token count and its optional breakdown.
type ContextCategory struct {
	Name   string            `json:"name"`
	Tokens int               `json:"tokens"`
	Note   string            `json:"note,omitempty"`
	Parts  []ContextCategory `json:"parts,omitempty"`
}

// ContextUsage is the provider's input count for the last request in context.
type ContextUsage struct {
	Input      int `json:"input"`
	CacheRead  int `json:"cache_read"`
	CacheWrite int `json:"cache_write"`
}

// HandoffResult is the document saved by the old session and its log-side path.
type HandoffResult struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

// ModelResult is the response to set_model.
type ModelResult struct {
	Model    string   `json:"model"`
	Thinking string   `json:"thinking"`
	Levels   []string `json:"levels"`
}

// ModelDetail describes a model's thinking levels, image support, and context window.
type ModelDetail struct {
	Levels []string `json:"thinking_levels"`
	Images bool     `json:"image_input"`
	Window int      `json:"context_window"`
}

// ModelCatalog lists available models, their capabilities, and the scoped selection.
type ModelCatalog struct {
	Models  []string               `json:"models"`
	Details map[string]ModelDetail `json:"details"`
	Scoped  []string               `json:"scoped,omitempty"`
}

// HostedAgent describes one working or waiting subagent. Age is measured on
// the host; a client need not share the host's clock. Tokens exclude workers.
type HostedAgent struct {
	ID          string          `json:"id"`
	ParentID    string          `json:"parent_id,omitempty"`
	Name        string          `json:"name"`
	Model       string          `json:"model"`
	Task        string          `json:"task"`
	Activity    string          `json:"activity"`
	State       agentinfo.State `json:"state"`
	CanDelegate bool            `json:"can_delegate"`
	AgeMS       int64           `json:"age_ms"`
	Tokens      int             `json:"tokens"`
}

// TaskOutputResult is the bounded tail of a hosted task's log. LogPath, if
// present, names the full log on the host for display only.
type TaskOutputResult struct {
	Command string `json:"command"`
	LogPath string `json:"log_path,omitempty"`
	Text    string `json:"text"`
}
