package terminalapi

import (
	"github.com/cheetahbyte/axon/internal/agentinfo"
)

type HandoffResult struct {
	Source string `json:"source"`
	Text   string `json:"text"`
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
