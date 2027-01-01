package wire

// To send files, POST the chat request as ContentUpload: first a part named
// UploadRequest holding the AssistantChatRequest, then one part named
// UploadFile with a file name for each file, within the limits of package
// attachment. The host keeps its own copies and stores nothing by the
// client's name for a path. Files belong to the request a RequestID names: a
// resend with other names, contents or order is CodeRequestConflict. Ask
// HostInfo.Attachments first.
//
// A saved file is read by its turn and its zero-based index in
// TurnItem.Attachments, whose Path is empty for a paired client.

const (
	UploadRequest = "request"
	UploadFile    = "file"
)

const CodeUnknownAttachment ErrorCode = "unknown_attachment"

type AssistantChatRequest struct {
	// RequestID deduplicates a resend, as in StartRequest: the same ID,
	// assistant, prompt, files, model and skill selection report the turn
	// already started.
	RequestID string `json:"request_id"`
	Prompt    string `json:"prompt"`
	Upstream  string `json:"upstream,omitempty"`
	Model     string `json:"model,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Skill     string `json:"skill,omitempty"`
	Questions bool   `json:"questions,omitempty"`
	TimeoutMS int64  `json:"timeout_ms,omitempty"`
}

const CodeUnknownAssistant ErrorCode = "unknown_assistant"

// EventProjectSession reports work started by a dedicated project chat,
// once on acceptance and once on settlement. Main chat work is in its transcript.
const EventProjectSession EventKind = "project_session"

type ProjectSession struct {
	SourceRunID    string `json:"source_run_id"`
	RunID          string `json:"run_id"`
	ConversationID string `json:"conversation_id"`
	Project        string `json:"project,omitempty"`
	// Outcome is empty when the work was accepted, and set when it settled.
	Outcome string `json:"outcome,omitempty"`
}
