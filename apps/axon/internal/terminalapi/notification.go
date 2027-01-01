package terminalapi

import (
	"github.com/cheetahbyte/axon/internal/core"
)

// Notification is one update the session sent without a request.
type Notification struct {
	Waiting        bool   // provider_wait
	ApplyReply     func() // local callback ordered with server notifications
	Type           string
	Driver         string // control_changed: who gives instructions now, "user" or "bot"
	Source         string
	SubagentID     string
	OperationID    string
	Event          *core.Event
	OpStarted      *OperationStarted
	OpFinished     *OperationFinished
	Question       *QuestionEvent
	QuestionClosed *QuestionClosed
	StateChanged   *StateChangedEvent // state_changed
	Runtime        *RuntimeState      // runtime_changed
	Agents         []HostedAgent      // agents_changed: all live subagents, and nothing else of the state
}

// OperationStarted is the operation_started notification payload.
type OperationStarted struct {
	OperationID string `json:"operation_id"`
	Kind        string `json:"kind"`
	RequestID   *int64 `json:"request_id"`
}

// OperationFinished is the operation_finished notification payload.
type OperationFinished struct {
	OperationID           string  `json:"operation_id"`
	Outcome               string  `json:"outcome"`
	Error                 *Error  `json:"error"`
	UndeliveredRequestIDs []int64 `json:"undelivered_request_ids"`
}

// QuestionEvent is the question notification payload.
type QuestionEvent struct {
	OperationID string        `json:"operation_id"`
	QuestionID  string        `json:"question_id"`
	Header      string        `json:"header"`
	Question    string        `json:"question"`
	Choices     []core.Choice `json:"choices"`
	Multi       bool          `json:"multi"`
	Step        int           `json:"step"`
	Steps       int           `json:"steps"`
	Back        bool          `json:"back"`
	Previous    *core.Reply   `json:"previous"`
}

// Prompt is the question as the terminal shows it.
func (q *QuestionEvent) Prompt() core.Prompt {
	return core.Prompt{Header: q.Header, Question: q.Question, Choices: q.Choices, Multi: q.Multi,
		Back: q.Back, Prev: q.Previous, Step: q.Step, Steps: q.Steps}
}

// QuestionClosed is the question_closed notification payload.
type QuestionClosed struct {
	OperationID string `json:"operation_id"`
	QuestionID  string `json:"question_id"`
	Reason      string `json:"reason"`
}

// StateChangedEvent is the state_changed notification payload.
type StateChangedEvent struct {
	SessionID string   `json:"session_id,omitempty"`
	Model     string   `json:"model"`
	Thinking  string   `json:"thinking"`
	Levels    []string `json:"levels"`
	ReadOnly  bool     `json:"read_only"`
	Cwd       string   `json:"cwd"`
}
