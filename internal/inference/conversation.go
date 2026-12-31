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
// earlier turns plus the new prompt. Run is not subject to it.
const MaxContextBytes = 4 << 20

// DefaultContextBytes mirrors Soma's million-token Claude subscription
// windows without a catalog request. Budget one byte per token and reserve
// a quarter for schemas, framing and output.
func DefaultContextBytes(model string) int {
	switch strings.ReplaceAll(model, ".", "-") {
	case "claude-opus-5-6", "claude-sonnet-5-6", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-2":
		return lowWater(1_000_000)
	default:
		return 256 << 10
	}
}

const maxRunIDLen = 128

// Turn is one earlier execution of a conversation as recorded by the
// caller.
type Turn struct {
	Prompt, Answer string
	// Attachments were sent with Prompt.
	Attachments []Attachment
	// Outcome is the recorded outcome: "completed", "incomplete",
	// "cancelled" or "failed"; "interrupted" or "stopped" once recovered;
	// otherwise "unfinished".
	Outcome string
	// Retained is true when the execution retained its replies and tool
	// results for context. Replies then carry text, arguments and results.
	Retained bool
	// Replies are the committed replies in request order.
	Replies []PriorReply
	// Snapshot is the context a follow-up was answered from, or a
	// handoff record, sent before Prompt in the same message; empty for
	// other turns.
	Snapshot string
	// Steering is the steering the execution delivered, in order.
	Steering []PriorSteering
	// Notices are the results of the execution's delegated children: those
	// it received, in delivery order, then those recorded after it ended
	// (Late), in record order.
	Notices []PriorNotice
}

// PriorNotice is the recorded result of a child an earlier execution
// delegated. Before is as for PriorSteering: a retained turn sends a
// received result where it was sent, after that request's steering; a
// summarized turn appends it to the prompt after its steering. A Late
// result, recorded after the execution ended without reaching it, follows
// the turn, labeled as never received. Results are evidence the execution
// received like its answer, not tool payloads, so both kinds of turn send
// their text.
type PriorNotice struct {
	Notice
	Before int
	Late   bool
}

// PriorSteering is steering an earlier execution delivered. Before is the
// index of the reply whose request delivered it, or len(Replies) when that
// request has no committed reply. A retained turn sends it where it was
// sent; a summarized turn appends it to the prompt.
type PriorSteering struct {
	ID, Text string
	Before   int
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
	CallRefused    CallState = "refused"     // not dispatched: rejected (or, in older history, denied) before it ran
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
	// Handle is the stable ID of the call's operation. It names the result
	// when it is masked (MaskedResult.Handle); a confirmed result without
	// one is never masked.
	Handle string
}

// PriorResult is the exact tool result an earlier call sent to the model.
type PriorResult struct {
	Content string
	IsError bool
	// Masked is true when an earlier request recorded this result as
	// masked (RequestStart.Masked). It is then sent masked again, and
	// Content is what context_recall returns.
	Masked bool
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

// Validate checks cfg and prompt as RunConversation
// does before it knows the earlier turns, without contacting Soma. Use it to
// reject a request before admitting it to durable history. Errors are
// *InputError values.
func Validate(_ context.Context, cfg Config, prompt string) error {
	if err := validate(cfg, prompt); err != nil {
		return err
	}
	if len(prompt) > MaxContextBytes {
		return &InputError{Field: "prompt", Message: "the prompt exceeds Callosum's context limit; shorten it"}
	}
	return nil
}

// CheckContext rebuilds the context prior and prompt would send and checks
// it against limit bytes (0 uses the fallback default), without contacting Soma.
// Use it before admitting a continuation. It returns a *LimitError when the
// context is too large, and an *InputError for a limit below 0 or above
// MaxContextBytes ("context") or malformed history ("history").
func CheckContext(limit int, prior []Turn, prompt string) error {
	return CheckSnapshotContext(limit, prior, "", prompt)
}

// CheckSnapshotContext is CheckContext for a run that sends snapshot
// before prompt, like a durable run with Durable.Snapshot.
func CheckSnapshotContext(limit int, prior []Turn, snapshot, prompt string) error {
	return CheckRunContext(limit, prior, snapshot, "", nil, prompt)
}

// TurnSize is what one earlier turn adds to a continuation's context.
type TurnSize struct {
	Bytes int // counted as the context limit counts them, masks applied
	// Retained is true when the turn is sent with its exact replies, calls
	// and results; otherwise it is sent as its answer and a labeled summary.
	Retained bool
	// Masked counts the turn's tool results that are sent masked, and
	// MaskedBytes the original bytes they hide.
	Masked, MaskedBytes int
}

// MeasureContext returns what each earlier turn in prior adds to the
// context a continuation sends, in order, without contacting Soma. Results
// already recorded as masked count as their masks. The sum plus the new
// prompt's length is the size CheckContext compares with the limit before
// it masks anything more. Malformed history fails like CheckContext.
func MeasureContext(prior []Turn) ([]TurnSize, error) {
	out := make([]TurnSize, len(prior))
	var msgs []soma.Message
	size := 0
	win := newWindow(0)
	for i, t := range prior {
		slots := len(win.slots)
		var err error
		if msgs, err = appendTurn(msgs, t, win); err != nil {
			return nil, err
		}
		// A turn may add to the last message of the turn before it.
		next := messageBytes(msgs)
		out[i] = TurnSize{Bytes: next - size, Retained: retainedTurn(t)}
		size = next
		for _, s := range win.slots[slots:] {
			if s.masked {
				out[i].Masked++
				out[i].MaskedBytes += len(s.original)
			}
		}
	}
	return out, nil
}

// Relief is what masking under pressure would do to a context.
type Relief struct {
	// Results is the number of tool results that would be newly masked, and
	// Bytes the original bytes they hide.
	Results, Bytes int
	// Size is the context size afterwards.
	Size int
}

// PlanRelief reports what a continuation of prior with prompt would mask
// under limit bytes (0 uses the fallback default), without contacting Soma or
// recording anything. Results is 0 when the context fits as it is. The
// continuation is refused when Size still exceeds the limit. Errors are as
// for CheckContext.
func PlanRelief(limit int, prior []Turn, prompt string) (Relief, error) {
	limit, err := contextLimit(limit)
	if err != nil {
		return Relief{}, err
	}
	win := newWindow(limit)
	msgs, size, err := buildContext(prior, "", prompt, nil, win)
	if err != nil {
		return Relief{}, err
	}
	out := Relief{Size: win.relieve(msgs, size)}
	for _, m := range win.pending {
		out.Results++
		out.Bytes += m.Bytes
	}
	return out, nil
}

func contextLimit(limit int) (int, error) {
	if limit < 0 || limit > MaxContextBytes {
		return 0, &InputError{Field: "context", Message: "the context limit must be from 1 to 4194304 bytes"}
	}
	if limit == 0 {
		return DefaultContextBytes(""), nil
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
	msgs, size, err := conversationInput(ctx, cfg, runID, prior, "", prompt, nil, nil)
	if err != nil {
		return Result{}, err
	}
	return runText(ctx, cfg, runInput{runID: runID, msgs: msgs, size: size, limit: DefaultContextBytes(cfg.Model)}, obs)
}

// conversationInput validates the input of RunConversation and RunDurable
// and returns the messages to send and their context size. Maskable
// results are registered in win, and those already masked are sent masked.
func conversationInput(ctx context.Context, cfg Config, runID string, prior []Turn, snapshot, prompt string, files []Attachment, win *window) ([]soma.Message, int, error) {
	if err := Validate(ctx, cfg, prompt); err != nil {
		return nil, 0, err
	}
	if runID == "" || len(runID) > maxRunIDLen || strings.IndexFunc(runID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return nil, 0, &InputError{Field: "run", Message: "the run ID is missing or malformed"}
	}
	return buildContext(prior, snapshot, prompt, files, win)
}

func historyError(msg string) error { return &InputError{Field: "history", Message: msg} }

// buildContext returns the messages for prior and prompt, preceded by
// snapshot when set, and their size: the bytes of every text and argument
// sent. win, which may be nil, is told of every maskable result.
func buildContext(prior []Turn, snapshot, prompt string, files []Attachment, win *window) ([]soma.Message, int, error) {
	var msgs []soma.Message
	for _, t := range prior {
		var err error
		if msgs, err = appendTurn(msgs, t, win); err != nil {
			return nil, 0, err
		}
	}
	msgs = appendPrompt(msgs, promptMessage(snapshot, prompt, files))
	return msgs, messageBytes(msgs), nil
}

// appendPrompt appends a turn's user message, as extra blocks when the
// latest message is already a user message: the late results of the turn
// before.
func appendPrompt(msgs []soma.Message, m soma.Message) []soma.Message {
	if n := len(msgs); n > 0 && msgs[n-1].Role == soma.RoleUser {
		last := msgs[n-1]
		last.Blocks = append(append([]soma.Block(nil), last.Blocks...), m.Blocks...)
		msgs[n-1] = last
		return msgs
	}
	return append(msgs, m)
}

// appendTurn appends the messages of earlier turn t. They only ever change
// messages from the turn's own prompt on, or the trailing user message of
// the turn before.
func appendTurn(msgs []soma.Message, t Turn, win *window) ([]soma.Message, error) {
	if !turnOutcomes[t.Outcome] {
		return nil, historyError("an earlier turn has an unknown outcome")
	}
	if strings.TrimSpace(t.Prompt) == "" || (t.Outcome == string(OutcomeCompleted) && strings.TrimSpace(t.Answer) == "") {
		return nil, historyError("a completed earlier turn has no prompt or answer")
	}
	msgs = appendPrompt(msgs, promptMessage(t.Snapshot, t.Prompt, t.Attachments))
	var err error
	if retainedTurn(t) {
		msgs, err = appendRetained(msgs, t.Replies, t.Steering, t.Notices, win)
	} else {
		msgs = appendSteering(msgs, steersBefore(t.Steering, func(int) bool { return true }))
		msgs = appendNotices(msgs, t.Notices, func(int) bool { return true })
		msgs, err = appendSummary(msgs, t)
	}
	if err != nil {
		return nil, err
	}
	if t.Outcome != string(OutcomeCompleted) {
		msgs = appendNote(msgs, endingNote(t.Outcome))
	}
	for _, n := range t.Notices {
		if n.Late {
			msgs = appendUserText(msgs, lateNoticeText(n.Notice))
		}
	}
	return msgs, nil
}

// appendNotices appends the received results whose Before index matches,
// each as user text.
func appendNotices(msgs []soma.Message, notices []PriorNotice, match func(before int) bool) []soma.Message {
	for _, n := range notices {
		if !n.Late && match(n.Before) {
			msgs = appendUserText(msgs, noticeText(n.Notice))
		}
	}
	return msgs
}

// retainedTurn reports whether t is sent with its exact exchanges.
func retainedTurn(t Turn) bool { return t.Retained && len(t.Replies) > 0 }

// messageBytes is the size the context limit counts: the bytes of every
// text and argument sent, and a fixed amount for each image.
func messageBytes(msgs []soma.Message) int {
	size := 0
	for _, m := range msgs {
		for _, b := range m.Blocks {
			size += len(b.Text) + len(b.Args)
			if b.Type == soma.BlockImage {
				size += imageContextBytes
			}
		}
	}
	return size
}

// sentCalls returns the calls of rp that are sent: none for an aborted
// reply, whose calls were incomplete and dispatched nothing.
func sentCalls(rp PriorReply) []PriorCall {
	if rp.Aborted {
		return nil
	}
	return rp.Calls
}

// promptMessage is a turn's user message: the snapshot, if any, then the
// prompt and its attachments.
func promptMessage(snapshot, prompt string, files []Attachment) soma.Message {
	m := userMessage(prompt)
	m.Blocks = append(m.Blocks, attachmentBlocks(files)...)
	if snapshot != "" {
		m.Blocks = append([]soma.Block{{Type: soma.BlockText, Text: snapshot}}, m.Blocks...)
	}
	return m
}

// steersBefore returns the steering whose Before index matches.
func steersBefore(steering []PriorSteering, match func(before int) bool) []Steer {
	var out []Steer
	for _, s := range steering {
		if match(s.Before) {
			out = append(out, Steer{ID: s.ID, Text: s.Text})
		}
	}
	return out
}

// appendRetained appends a retained turn's exact replies, each call
// followed by exactly one result in call order, with its steering and
// received results where the run sent them: before the reply of the
// request that delivered them. Only tool results register in win: a
// result is evidence the run received, never masked.
func appendRetained(msgs []soma.Message, replies []PriorReply, steering []PriorSteering, notices []PriorNotice, win *window) ([]soma.Message, error) {
	for i, rp := range replies {
		at := func(before int) bool { return before == i }
		msgs = appendSteering(msgs, steersBefore(steering, at))
		msgs = appendNotices(msgs, notices, at)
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
			win.addPrior(msgs, c, text, isErr)
		}
	}
	after := func(before int) bool { return before >= len(replies) }
	return appendNotices(appendSteering(msgs, steersBefore(steering, after)), notices, after), nil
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
