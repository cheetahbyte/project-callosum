package wire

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
