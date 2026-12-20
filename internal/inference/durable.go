package inference

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/cheetahbyte/soma/pkg/soma"
)

// Access is the tool grant of a durable run.
type Access string

// Access modes.
const (
	AccessNone     Access = "none"         // no tools are offered
	AccessReadOnly Access = "read_only"    // list and read
	AccessWrite    Access = "allow_write"  // list, read, write and edit
	AccessNative   Access = "allow_native" // list, read, write, edit and shell
)

// Decision is the authority decision for one tool call.
type Decision string

// Authority decisions.
const (
	// DecisionAllowed means the call was dispatched to the handler.
	DecisionAllowed Decision = "allowed"
	// DecisionDenied means the grant refused the call: a file-tool path
	// leaves the workspace lexically. It was not dispatched.
	DecisionDenied Decision = "denied"
	// DecisionRejected means the tool is unknown or not offered, or its
	// arguments are invalid. It was not dispatched.
	DecisionRejected Decision = "rejected"
)

// RequestStart identifies a model request about to be sent.
type RequestStart struct {
	RequestID string
	Number    int // 1-based within the run
}

// RequestEnd is the settled state of one model request.
type RequestEnd struct {
	RequestID string
	// Outcome is OutcomeCompleted for any settled reply, including one that
	// asks for tools; otherwise incomplete, cancelled or failed.
	Outcome      Outcome
	Upstream     UpstreamOutcome
	FinishReason string
	// Usage is this request's reported usage; nil when none was reported.
	Usage *Usage
	// Reply is the reply that arrived for the request, settled or aborted;
	// nil when none arrived. It holds model text and raw arguments, so a
	// recorder stores them only where context retention allows.
	Reply *Reply
}

// Reply is the model's reply to one request.
type Reply struct {
	Text string
	// Aborted is true when the stream was cancelled, broke or was aborted
	// before the reply settled. Its calls were incomplete and authorized
	// nothing, so Calls is nil then.
	Aborted bool
	// Calls lists the reply's tool call blocks in reply order. It is nil
	// when the batch has missing, malformed or duplicate call IDs: such a
	// batch authorized nothing and cannot be paired with results.
	Calls []ReplyCall
}

// ReplyCall is one tool call block of a reply, as the model sent it.
type ReplyCall struct {
	Position  int // 0-based index among the reply's call blocks
	CallID    string
	Tool      string // the offered tool name, or "unknown"
	Name      string // the name the model sent
	Arguments json.RawMessage
}

// OperationIntent describes a tool operation before it is dispatched or
// refused. It carries no arguments, only their digest.
type OperationIntent struct {
	OperationID string
	RequestID   string // the request whose reply asked for the call
	CallID      string // the model's call ID, to pair with the transcript
	Position    int    // the call's ReplyCall.Position in that reply
	Name        string // the offered tool name, or "unknown"
	Decision    Decision
	// ArgsSHA256 is the hex SHA-256 of the raw arguments the model sent.
	ArgsSHA256 string
	// Path is set only for an allowed write or edit: the cleaned,
	// slash-separated workspace-relative path it targets.
	Path string
}

// OperationEnd is the settled state of one tool operation.
type OperationEnd struct {
	OperationID string
	Name        string
	Decision    Decision
	Outcome     ToolOutcome
	Dispatched  bool // the handler was called
	ShellStatus string
	ExitCode    *int
	ChangedPath string
	// Result and IsError are exactly the tool result the model was sent,
	// after capping; empty for a call cancelled before dispatch. A
	// recorder stores them only where context retention allows.
	Result  string
	IsError bool
}

// Recorder persists work history. Begin* is called before the request is
// sent or the handler runs; an error stops the run before that dispatch.
// Finish* is called after the request or operation settled; an error stops
// the run before anything else is sent or run. Every call gets a context
// that the run's cancellation does not cancel (context.WithoutCancel), so a
// user's cancellation never turns into a store failure. Calls are made
// serially from the goroutine running the run.
type Recorder interface {
	BeginRequest(context.Context, RequestStart) error
	FinishRequest(context.Context, RequestEnd) error
	BeginOperation(context.Context, OperationIntent) error
	FinishOperation(context.Context, OperationEnd) error
}

// Durable configures a RunDurable run.
type Durable struct {
	// RunID is supplied by the caller and validated like RunConversation's.
	RunID string
	// Prior holds earlier turns, sent as in RunConversation.
	Prior []Turn
	// MaxContextBytes caps the rebuilt context as CheckContext does; 0
	// means the MaxContextBytes constant.
	MaxContextBytes int
	Access          Access
	// Call performs tool calls as in RunWithTools; required unless Access
	// is AccessNone.
	Call func(context.Context, string, json.RawMessage) (string, error)
	// Recorder is required.
	Recorder Recorder
}

// Safe messages for store failures.
const (
	storeRequestNotSent = "work history could not be saved; the request was not sent"
	storeToolNotRun     = "work history could not be saved; the tool was not run"
	storeStopped        = "work history could not be saved; the run stopped before sending or running anything further"
)

// RunDurable runs prompt after the turns in d.Prior under d.RunID with the
// tools d.Access grants, recording each model request and tool operation
// through d.Recorder before it is dispatched and after it settles. A
// recorder error stops the run with FailStore; it wins over a concurrent
// cancellation. With AccessNone it behaves like RunConversation; otherwise
// like RunWithTools, RunWithWrites or RunNative with the prior turns sent
// first. A rebuilt context over d.MaxContextBytes fails with FailLimit
// before any request is recorded or sent; a limit below 0 or above the
// MaxContextBytes constant is an *InputError ("context").
func RunDurable(ctx context.Context, cfg Config, prompt string, obs Observer, d Durable) (Result, error) {
	msgs, size, err := conversationInput(ctx, cfg, d.RunID, d.Prior, prompt)
	if err != nil {
		return Result{}, err
	}
	limit, err := contextLimit(d.MaxContextBytes)
	if err != nil {
		return Result{}, err
	}
	if d.Recorder == nil {
		return Result{}, &InputError{Field: "run", Message: "no work history recorder is configured"}
	}
	in := runInput{runID: d.RunID, msgs: msgs, size: size, limit: limit, rec: d.Recorder}
	var tools toolset
	switch d.Access {
	case AccessNone:
		return runText(ctx, cfg, in, obs)
	case AccessReadOnly:
		tools = readTools
	case AccessWrite:
		tools = writeTools
	case AccessNative:
		tools = nativeTools
	default:
		return Result{}, &InputError{Field: "tools", Message: "the tool access mode is unknown"}
	}
	if d.Call == nil {
		return Result{}, &InputError{Field: "tools", Message: "no tool handler is configured"}
	}
	return runTools(ctx, cfg, in, obs, d.Call, tools)
}

// runInput is the validated input of one run.
type runInput struct {
	runID string
	msgs  []soma.Message
	size  int      // the context size checked against limit
	limit int      // the context limit; 0 for runs without one
	rec   Recorder // nil for runs without work history
}

// overLimit ends a run whose context exceeds its limit before any request.
// r.mu is held or the run is not yet shared.
func (r *run) overLimit(s runInput) bool {
	if s.limit == 0 || s.size <= s.limit {
		return false
	}
	r.res.Upstream = UpstreamNotDispatched
	r.fail(FailLimit, 0, (&LimitError{Size: s.size, Limit: s.limit}).Error())
	return true
}

// setStoreFailure records the first store failure; the run ends with it.
func (r *run) setStoreFailure(msg string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.storeFailure == "" {
		r.storeFailure = msg
	}
}

// applyStoreFailure makes a recorded store failure the outcome. r.mu is held.
func (r *run) applyStoreFailure() {
	if r.storeFailure == "" {
		return
	}
	r.fail(FailStore, 0, r.storeFailure)
	r.res.Partial = r.res.Text != ""
}

// openRequest records the intent of request n. It returns false when the
// run must stop: the store failed (recorded in r), or ctx ended after the
// intent committed, which is recorded as not dispatched.
func (r *run) openRequest(ctx context.Context, rec Recorder, reqID string, n int) bool {
	if rec == nil {
		return true
	}
	if err := rec.BeginRequest(context.WithoutCancel(ctx), RequestStart{RequestID: reqID, Number: n}); err != nil {
		r.setStoreFailure(storeRequestNotSent)
		return false
	}
	if ctx.Err() == nil {
		return true
	}
	r.closeRequest(ctx, rec, RequestEnd{RequestID: reqID, Outcome: contextOutcome(ctx.Err()), Upstream: UpstreamNotDispatched})
	return false
}

// closeRequest records a settled request. It returns false when the store
// failed (recorded in r).
func (r *run) closeRequest(ctx context.Context, rec Recorder, end RequestEnd) bool {
	if rec == nil {
		return true
	}
	if err := rec.FinishRequest(context.WithoutCancel(ctx), end); err != nil {
		r.setStoreFailure(storeStopped)
		return false
	}
	return true
}

// settledRequest describes one settled request for the recorder: its
// requestEnd and the reply that arrived, with call tool labels from tools.
func settledRequest(ctx context.Context, reqID string, msg soma.Message, err error, tools toolset) RequestEnd {
	end := requestEnd(ctx, reqID, msg, err)
	if msg.Role == "" || end.Upstream != UpstreamReported {
		return end
	}
	reply := &Reply{Text: msg.Text(), Aborted: ctx.Err() != nil || err != nil || msg.StopReason == soma.StopAborted}
	end.Reply = reply
	if reply.Aborted {
		return end
	}
	seen := map[string]bool{}
	for _, b := range msg.Blocks {
		if b.Type != soma.BlockToolCall {
			continue
		}
		if !validCallID(b.CallID) || seen[b.CallID] {
			reply.Calls = nil
			return end
		}
		seen[b.CallID] = true
		c := toolCall{name: b.Name, offered: tools.offers(b.Name)}
		reply.Calls = append(reply.Calls, ReplyCall{Position: len(reply.Calls), CallID: b.CallID, Tool: c.toolName(), Name: b.Name, Arguments: b.Args})
	}
	return end
}

// argsDigest is the hex SHA-256 of raw tool arguments.
func argsDigest(raw json.RawMessage) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// requestEnd describes one settled request from its stream result, with the
// same upstream and finish-reason rules as complete.
func requestEnd(ctx context.Context, reqID string, msg soma.Message, err error) RequestEnd {
	end := RequestEnd{RequestID: reqID, Usage: toUsage(msg.Usage), Outcome: OutcomeFailed, Upstream: UpstreamUnknown}
	reply := msg.Role != ""
	if reply && msg.StopReason != soma.StopAborted {
		end.FinishReason = string(msg.StopReason)
	}
	var pe *soma.ProviderError
	switch {
	case ctx.Err() != nil:
		// Soma substitutes an empty reply when the abort was not settled.
		if msg.Usage != nil || len(msg.Blocks) > 0 {
			end.Upstream = UpstreamReported
		}
		end.Outcome = contextOutcome(ctx.Err())
	case err == nil:
		end.Upstream = UpstreamReported
		switch msg.StopReason {
		case soma.StopEnd, soma.StopToolCalls, "":
			end.Outcome = OutcomeCompleted
		case soma.StopLength:
			end.Outcome = OutcomeIncomplete
		default:
			// Any other stop reason is not a usable reply.
		}
	case errors.As(err, &pe):
		end.Upstream = upstreamOutcome(pe, reply)
	}
	return end
}

// contextOutcome is the outcome of work stopped by the run's context: a
// passed deadline fails, a cancellation is cancelled.
func contextOutcome(err error) Outcome {
	if errors.Is(err, context.DeadlineExceeded) {
		return OutcomeFailed
	}
	return OutcomeCancelled
}

func toUsage(u *soma.Usage) *Usage {
	if u == nil {
		return nil
	}
	return &Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite}
}
