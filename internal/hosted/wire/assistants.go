package wire

// # Assistants
//
// A durable host also serves the main chats of its runtime's assistants
// (spec 0058), on the socket and to paired clients:
//
//	GET  /v1/assistants                                 -> runtime.AssistantsView
//	GET  /v1/skills                                     -> runtime.SkillsView: the host user's skills
//	GET  /v1/assistants/{id}/chat                       -> runtime.ConversationView
//	GET  /v1/assistants/{id}/work/{run}                 -> runtime.ConversationView of project work the chat started
//	GET  /v1/assistants/{id}/chat/{run}/attachments/{index} -> the bytes of that saved file
//	GET  /v1/assistants/{id}/runs/{run}/screenshots     -> desktop.EvidenceView of a chat turn or project work it started
//	GET  /v1/assistants/{id}/runs/{run}/screenshots/{operation} -> the PNG that operation took
//	POST /v1/assistants/{id}/chat AssistantChatRequest  -> StartResponse (201 new, 200 duplicate)
//	POST /v1/assistants/{id}/stop                       -> RunsResponse: the turns it stopped
//
// A turn is a run of the host: observe it with GET /v1/runs/{id}/events. It
// stays active while project work it started is still going, so its outcome
// follows that work. Stop cancels only the main chat's current turn, never
// project work an earlier turn started, and is idempotent. A disconnect
// stops nothing.
//
// # Attachments
//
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

// Part names of an upload.
const (
	UploadRequest = "request"
	UploadFile    = "file"
)

// CodeUnknownAttachment is 404: the turn has no file there, or the host no
// longer has it as it was sent.
const CodeUnknownAttachment ErrorCode = "unknown_attachment"

// AssistantChatRequest sends one message to an assistant's main chat.
type AssistantChatRequest struct {
	// RequestID deduplicates a resend, as in StartRequest: the same ID,
	// assistant, prompt, files, model and skill selection report the turn
	// already started.
	RequestID string `json:"request_id"`
	Prompt    string `json:"prompt"`
	// Upstream, Model and Effort optionally select the model for this turn.
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// Skill optionally names one skill of the host's user for this turn. Ask
	// HostInfo.Skills first.
	Skill string `json:"skill,omitempty"`
	// Questions lets the turn ask its user (see threads.go). Ask
	// HostInfo.Questions first.
	Questions bool `json:"questions,omitempty"`
	// TimeoutMS bounds the turn; 0 selects the host's default.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// CodeUnknownAssistant is 404: no active assistant has that ID.
const CodeUnknownAssistant ErrorCode = "unknown_assistant"

// EventProjectSession reports work started by a dedicated project chat,
// once on acceptance and once on settlement. Main chat work is in its transcript.
const EventProjectSession EventKind = "project_session"

// ProjectSession identifies project work started by a chat turn.
type ProjectSession struct {
	SourceRunID    string `json:"source_run_id"` // the chat turn
	RunID          string `json:"run_id"`
	ConversationID string `json:"conversation_id"`
	Project        string `json:"project,omitempty"`
	// Outcome is empty when the work was accepted, and set when it settled.
	Outcome string `json:"outcome,omitempty"`
}
