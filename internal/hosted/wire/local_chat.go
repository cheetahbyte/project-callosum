package wire

import "slices"

// LocalChatRequest starts a main or dedicated project chat on the private
// socket. It never accepts a remote client's filesystem paths.
type LocalChatRequest struct {
	RequestID   string   `json:"request_id"`
	AssistantID string   `json:"assistant_id"`
	ProjectID   string   `json:"project_id,omitempty"`
	Prompt      string   `json:"prompt"`
	Skill       string   `json:"skill,omitempty"`
	Attachments []string `json:"attachments,omitempty"`
	Upstream    string   `json:"upstream,omitempty"`
	Model       string   `json:"model,omitempty"`
	Effort      string   `json:"effort,omitempty"`
	Questions   bool     `json:"questions,omitempty"`
	TimeoutMS   int64    `json:"timeout_ms,omitempty"`
	Workspace   string   `json:"workspace,omitempty"`
}

// CommandPreview is bounded, redacted and local to the running operation.
type CommandPreview struct {
	ID        string `json:"id"`
	Command   string `json:"command"`
	Truncated bool   `json:"truncated,omitempty"`
}

// UpdateCommands replaces one operation without changing a previous snapshot.
func UpdateCommands(current []CommandPreview, id, command string, truncated, finished bool) []CommandPreview {
	next := slices.Clone(current)
	i := slices.IndexFunc(next, func(p CommandPreview) bool { return p.ID == id })
	if finished {
		if i >= 0 {
			return slices.Delete(next, i, i+1)
		}
		return current
	}
	p := CommandPreview{ID: id, Command: command, Truncated: truncated}
	if i < 0 {
		return append(next, p)
	}
	next[i] = p
	return next
}
