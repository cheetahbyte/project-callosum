package wire

// # Assistants
//
// A durable host also serves the main chats of its runtime's assistants
// (spec 0058), on the socket and to paired clients:
//
//	GET  /v1/assistants                                 -> runtime.AssistantsView
//	GET  /v1/assistants/{id}/chat                       -> runtime.ConversationView
//	POST /v1/assistants/{id}/chat AssistantChatRequest  -> StartResponse (201 new, 200 duplicate)
//	POST /v1/assistants/{id}/stop                       -> RunsResponse: the turns it stopped
//
// A turn is a run of the host: observe it with GET /v1/runs/{id}/events. It
// stays active while project work it started is still going, so its outcome
// follows that work. Stop cancels only the main chat's current turn, never
// project work an earlier turn started, and is idempotent. A disconnect
// stops nothing.

// AssistantChatRequest sends one message to an assistant's main chat.
type AssistantChatRequest struct {
	// RequestID deduplicates a resend, as in StartRequest: the same ID,
	// assistant, prompt and model selection report the turn already started.
	RequestID string `json:"request_id"`
	Prompt    string `json:"prompt"`
	// Upstream, Model and Effort optionally select the model for this turn.
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	// TimeoutMS bounds the turn; 0 selects the host's default.
	TimeoutMS int64 `json:"timeout_ms,omitempty"`
}

// CodeUnknownAssistant is 404: no active assistant has that ID.
const CodeUnknownAssistant ErrorCode = "unknown_assistant"

// EventProjectSession reports project work a main chat turn started, once
// when it was accepted and once when it settled.
const EventProjectSession EventKind = "project_session"

// ProjectSession identifies project work started by a main chat turn.
type ProjectSession struct {
	SourceRunID    string `json:"source_run_id"` // the chat turn
	RunID          string `json:"run_id"`
	ConversationID string `json:"conversation_id"`
	Project        string `json:"project,omitempty"`
	// Outcome is empty when the work was accepted, and set when it settled.
	Outcome string `json:"outcome,omitempty"`
}
