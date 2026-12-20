package inference

import (
	"context"
	"encoding/json"
	"strings"
	"unicode"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// MaxContextBytes caps the text a conversation request may carry: every
// prompt, reply text, tool argument, tool result, summary and marker of the
// earlier turns plus the new prompt. It is a conservative stand-in for the
// model's context window, which Callosum does not know, and the largest limit
// a caller may configure. Run is not subject to it.
const MaxContextBytes = 256 << 10

const maxRunIDLen = 128

// Turn is one earlier execution of a conversation as recorded by the
// caller.
type Turn struct {
	Prompt, Answer string
	// Outcome is the recorded outcome: "completed", "incomplete",
	// "cancelled" or "failed"; "interrupted" or "stopped" once recovered;
	// otherwise "unfinished".
	Outcome string
	// Retained is true when the execution retained its replies and tool
	// results for context. Replies then carry text, arguments and results.
	Retained bool
	// Replies are the committed replies in request order.
	Replies []PriorReply
}

// PriorReply is one committed reply of an earlier execution.
type PriorReply struct {
	Text    string // retained only
	Aborted bool
	Calls   []PriorCall // in reply order; an aborted reply's calls are never sent
}

// CallState is the derived state of an earlier tool call.
type CallState string

// Earlier call states.
const (
	CallConfirmed  CallState = "confirmed"   // settled, with a known effect
	CallUnknown    CallState = "unknown"     // started, but how it ended was not recorded
	CallNotStarted CallState = "not_started" // never started
	CallRefused    CallState = "refused"     // denied or rejected before it ran
)

// PriorCall is one tool call of an earlier reply.
type PriorCall struct {
	CallID string
	Name   string // retained: the name the model sent
	Tool   string // the offered tool or "unknown"
	// Arguments are the raw arguments the model sent; retained only.
	Arguments json.RawMessage
	State     CallState
	Result    *PriorResult // retained, settled results only
	// Detail is safe metadata for summaries, such as `changed "a.txt"`.
	Detail string
}

// PriorResult is the exact tool result an earlier call sent to the model.
type PriorResult struct {
	Content string
	IsError bool
}

// Fixed Callosum texts the model sees for earlier work.
const (
	abortedNote       = "[Callosum: this reply was aborted before it finished]"
	summaryHeader     = "[Callosum record: tool arguments and results of this execution were not retained]"
	confirmedNoResult = "confirmed: this call finished, but its result was not retained"
	unknownWording    = "this call started but how it ended was not recorded; it may have taken effect, verify before retrying"
	unknownResult     = "unknown: " + unknownWording
	notStartedResult  = "cancelled: this call never started"
	refusedResult     = "rejected: this call was refused before it ran"
)

func endingNote(outcome string) string {
	return "[Callosum: this execution ended " + outcome + " without a completed answer; nothing from it will run again]"
}

var turnOutcomes = map[string]bool{
	"completed": true, "incomplete": true, "cancelled": true, "failed": true,
	"interrupted": true, "stopped": true, "unfinished": true,
}

// Validate checks cfg, prompt and the context deadline as RunConversation
// does before it knows the earlier turns, without contacting Soma. Use it to
// reject a request before admitting it to durable history. Errors are
// *InputError values.
func Validate(ctx context.Context, cfg Config, prompt string) error {
	if err := validate(ctx, cfg, prompt); err != nil {
		return err
	}
	if len(prompt) > MaxContextBytes {
		return &InputError{Field: "prompt", Message: "the prompt exceeds Callosum's context limit; shorten it"}
	}
	return nil
}

// CheckContext rebuilds the context prior and prompt would send and checks
// it against limit bytes (0 means MaxContextBytes), without contacting Soma.
// Use it before admitting a continuation. It returns a *LimitError when the
// context is too large, and an *InputError for a limit below 0 or above
// MaxContextBytes ("context") or malformed history ("history").
func CheckContext(limit int, prior []Turn, prompt string) error {
	limit, err := contextLimit(limit)
	if err != nil {
		return err
	}
	_, size, err := buildContext(prior, prompt)
	if err != nil {
		return err
	}
	if size > limit {
		return &LimitError{Size: size, Limit: limit}
	}
	return nil
}

func contextLimit(limit int) (int, error) {
	if limit < 0 || limit > MaxContextBytes {
		return 0, &InputError{Field: "context", Message: "the context limit must be from 1 to 262144 bytes"}
	}
	if limit == 0 {
		return MaxContextBytes, nil
	}
	return limit, nil
}

// RunConversation sends prompt as a follow-up after every earlier turn in
// prior, in order, under the caller-supplied runID, offering no tools.
// Each turn is its prompt and then its replies: for a retained turn the
// exact replies, calls and one result per call in call order, with fixed
// markers for results that are not confirmed; otherwise a labeled summary
// of its calls and its answer. A turn that did not complete ends with a
// fixed note; a completed text-only turn is exactly its prompt and answer.
// It fails before any request with FailLimit when the rebuilt context
// exceeds MaxContextBytes, and with an *InputError like Run for invalid
// input, an invalid runID ("run") or malformed history ("history"), such
// as a turn without a prompt, a completed turn without an answer or an
// unknown outcome or call state. Otherwise it behaves like Run.
func RunConversation(ctx context.Context, cfg Config, runID string, prior []Turn, prompt string, obs Observer) (Result, error) {
	msgs, size, err := conversationInput(ctx, cfg, runID, prior, prompt)
	if err != nil {
		return Result{}, err
	}
	return runText(ctx, cfg, runInput{runID: runID, msgs: msgs, size: size, limit: MaxContextBytes}, obs)
}

// conversationInput validates the input of RunConversation and RunDurable
// and returns the messages to send and their context size.
func conversationInput(ctx context.Context, cfg Config, runID string, prior []Turn, prompt string) ([]soma.Message, int, error) {
	if err := Validate(ctx, cfg, prompt); err != nil {
		return nil, 0, err
	}
	if runID == "" || len(runID) > maxRunIDLen || strings.IndexFunc(runID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return nil, 0, &InputError{Field: "run", Message: "the run ID is missing or malformed"}
	}
	return buildContext(prior, prompt)
}

func historyError(msg string) error { return &InputError{Field: "history", Message: msg} }

// buildContext returns the messages for prior and prompt and their size:
// the bytes of every text and argument sent.
func buildContext(prior []Turn, prompt string) ([]soma.Message, int, error) {
	var msgs []soma.Message
	for _, t := range prior {
		if !turnOutcomes[t.Outcome] {
			return nil, 0, historyError("an earlier turn has an unknown outcome")
		}
		if strings.TrimSpace(t.Prompt) == "" || (t.Outcome == string(OutcomeCompleted) && strings.TrimSpace(t.Answer) == "") {
			return nil, 0, historyError("a completed earlier turn has no prompt or answer")
		}
		msgs = append(msgs, userMessage(t.Prompt))
		var err error
		if t.Retained && len(t.Replies) > 0 {
			msgs, err = appendRetained(msgs, t.Replies)
		} else {
			msgs, err = appendSummary(msgs, t)
		}
		if err != nil {
			return nil, 0, err
		}
		if t.Outcome != string(OutcomeCompleted) {
			msgs = appendNote(msgs, endingNote(t.Outcome))
		}
	}
	msgs = append(msgs, userMessage(prompt))
	size := 0
	for _, m := range msgs {
		for _, b := range m.Blocks {
			size += len(b.Text) + len(b.Args)
		}
	}
	return msgs, size, nil
}

// sentCalls returns the calls of rp that are sent: none for an aborted
// reply, whose calls were incomplete and authorized nothing.
func sentCalls(rp PriorReply) []PriorCall {
	if rp.Aborted {
		return nil
	}
	return rp.Calls
}

// appendRetained appends a retained turn's exact replies, each call
// followed by exactly one result in call order.
func appendRetained(msgs []soma.Message, replies []PriorReply) ([]soma.Message, error) {
	for _, rp := range replies {
		calls := sentCalls(rp)
		var blocks []soma.Block
		if rp.Text != "" {
			blocks = append(blocks, soma.Block{Type: soma.BlockText, Text: rp.Text})
		}
		seen := map[string]bool{}
		for _, c := range calls {
			if !validCallID(c.CallID) || seen[c.CallID] || c.Name == "" || (len(c.Arguments) > 0 && !json.Valid(c.Arguments)) {
				return nil, historyError("an earlier tool call has a missing or duplicate call ID, no name or malformed arguments")
			}
			seen[c.CallID] = true
			blocks = append(blocks, soma.Block{Type: soma.BlockToolCall, CallID: c.CallID, Name: c.Name, Args: c.Arguments})
		}
		if len(blocks) == 0 {
			continue // an empty aborted reply carries nothing
		}
		if rp.Aborted {
			blocks = append(blocks, soma.Block{Type: soma.BlockText, Text: abortedNote})
		}
		msgs = append(msgs, soma.Message{Role: soma.RoleAssistant, Blocks: blocks})
		for _, c := range calls {
			text, isErr, err := priorResult(c)
			if err != nil {
				return nil, err
			}
			msgs = append(msgs, soma.Message{Role: soma.RoleTool, CallID: c.CallID, ToolName: c.Name, IsError: isErr, Blocks: []soma.Block{{Type: soma.BlockText, Text: text}}})
		}
	}
	return msgs, nil
}

// priorResult is the result sent for an earlier call: the retained one, or
// a fixed marker for its state.
func priorResult(c PriorCall) (string, bool, error) {
	switch c.State {
	case CallConfirmed:
		if c.Result != nil {
			return c.Result.Content, c.Result.IsError, nil
		}
		return confirmedNoResult, false, nil
	case CallUnknown:
		return unknownResult, true, nil
	case CallNotStarted:
		return notStartedResult, true, nil
	case CallRefused:
		if c.Result != nil {
			return c.Result.Content, c.Result.IsError, nil
		}
		return refusedResult, true, nil
	}
	return "", false, historyError("an earlier tool call has an unknown state")
}

// appendSummary appends a turn without retained exchanges: a labeled record
// of its calls, if any, and its answer. It never sends a call.
func appendSummary(msgs []soma.Message, t Turn) ([]soma.Message, error) {
	var lines []string
	for _, rp := range t.Replies {
		for _, c := range sentCalls(rp) {
			if _, _, err := priorResult(c); err != nil {
				return nil, err
			}
			tool := c.Tool
			if tool == "" {
				tool = "unknown"
			}
			line := "- tool=" + tool + " state=" + string(c.State)
			if c.Detail != "" {
				line += " " + c.Detail
			}
			if c.State == CallUnknown {
				line += ": " + unknownWording
			}
			lines = append(lines, line)
		}
	}
	switch {
	case len(lines) > 0:
		text := summaryHeader + "\n" + strings.Join(lines, "\n")
		if t.Answer != "" {
			text += "\n\n" + t.Answer
		}
		msgs = append(msgs, assistantMessage(text))
	case t.Answer != "":
		msgs = append(msgs, assistantMessage(t.Answer))
	}
	return msgs, nil
}

// appendNote appends note as a final assistant text block, in a new
// assistant message unless the last message is assistant text.
func appendNote(msgs []soma.Message, note string) []soma.Message {
	if n := len(msgs); n > 0 && msgs[n-1].Role == soma.RoleAssistant && !hasCalls(msgs[n-1]) {
		last := msgs[n-1]
		last.Blocks = append(append([]soma.Block(nil), last.Blocks...), soma.Block{Type: soma.BlockText, Text: note})
		msgs[n-1] = last
		return msgs
	}
	return append(msgs, assistantMessage(note))
}

func assistantMessage(text string) soma.Message {
	return soma.Message{Role: soma.RoleAssistant, Blocks: []soma.Block{{Type: soma.BlockText, Text: text}}}
}
