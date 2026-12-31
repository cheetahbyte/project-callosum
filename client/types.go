package client

import (
	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// The types of the host contract. A field a host does not know is refused, so
// leave options unset that the host's version does not offer.
type (
	// HostInfo identifies a host: InstanceID, Workspace, Version, PID.
	HostInfo = wire.HostInfo
	// StartRequest is one prompt. RequestID and Prompt are required;
	// ConversationID continues a conversation, and ExpectedRunID refuses to
	// when another run came after the one named. Questions lets the run ask.
	StartRequest = wire.StartRequest
	// StartResponse is the accepted Run, or with Duplicate the run that
	// RequestID already started.
	StartResponse = wire.StartResponse
	// SteerRequest is one steering message; both fields are required.
	SteerRequest = wire.SteerRequest
	// SteerResponse reports recorded steering.
	SteerResponse = wire.SteerResponse
	// Snapshot is the state of a run up to Cursor.
	Snapshot = wire.Snapshot
	// Frame is one step of a stream: either an Event or a Snapshot.
	Frame = wire.Frame
	// Event is one observation. The field named after its Kind is set.
	Event = wire.Event
	// EventKind identifies an Event.
	EventKind = wire.EventKind
	// Tool is the progress of one tool operation, without its arguments or
	// results. Events with the same OperationID describe the same operation.
	Tool = wire.Tool
	// Request identifies a model request.
	Request = wire.Request
	// Steering reports what became of a steering message.
	Steering = wire.Steering
	// Diagnostic is a runtime notice, such as a preview of the running
	// operation (Activity).
	Diagnostic = wire.Diagnostic
	// RunActivity previews the current operation and usage.
	RunActivity = wire.RunActivity
	// OperationActivity previews an operation, redacted and bounded.
	OperationActivity = wire.OperationActivity
	// Status is the lifecycle of a run.
	Status = wire.Status
	// Result reports how a run ended.
	Result = wire.Result
	// Usage holds the token counts a provider reported.
	Usage = wire.Usage
	// Failure is why a run failed, safe to show.
	Failure = wire.Failure

	// Error is a request the host refused. Its Message is safe to show.
	Error = transport.Error
	// ErrorCode is the stable reason of an Error.
	ErrorCode = wire.ErrorCode
	// Position selects where Follow begins.
	Position = transport.Position
	// View is a run folded from frames. Its zero value is ready for Apply.
	View = transport.View
)

// AskUserTool is the Tool.Name of an operation that asks the user.
const AskUserTool = "ask_user"

// Event kinds.
const (
	EventStarted    = wire.EventStarted
	EventState      = wire.EventState
	EventText       = wire.EventText
	EventRequest    = wire.EventRequest
	EventTool       = wire.EventTool
	EventSteering   = wire.EventSteering
	EventDiagnostic = wire.EventDiagnostic
	EventOutcome    = wire.EventOutcome // the last event of a run
)

// Run statuses.
const (
	StatusActive   = wire.StatusActive
	StatusStopping = wire.StatusStopping
	StatusEnded    = wire.StatusEnded
)

// Reasons for a refusal that a program can act on.
const (
	CodeInvalidRequest       = wire.CodeInvalidRequest
	CodeInvalidConfiguration = wire.CodeInvalidConfiguration
	CodeUnknownRun           = wire.CodeUnknownRun
	CodeUnknownConversation  = wire.CodeUnknownConversation
	CodeRequestConflict      = wire.CodeRequestConflict
	CodeConversationBusy     = wire.CodeConversationBusy
	CodeStaleRevision        = wire.CodeStaleRevision
	CodeQuestionUnavailable  = wire.CodeQuestionUnavailable
	CodeNotSteerable         = wire.CodeNotSteerable
	CodeNotOwner             = wire.CodeNotOwner
	CodeWorkspaceMismatch    = wire.CodeWorkspaceMismatch
	CodeBusy                 = wire.CodeBusy
	CodeShuttingDown         = wire.CodeShuttingDown
	CodeInternal             = wire.CodeInternal
)

var (
	// ErrUnavailable reports that no host answers; nothing was sent.
	ErrUnavailable = transport.ErrUnavailable
	// ErrDisconnected reports a stream that broke before the run's end.
	ErrDisconnected = transport.ErrDisconnected
	// ErrProtocol reports a stream this version cannot read.
	ErrProtocol = transport.ErrProtocol
)

// IsCode reports whether err is an *Error with the given code.
func IsCode(err error, code ErrorCode) bool { return transport.IsCode(err, code) }

// Latest begins with a snapshot of the run.
func Latest() Position { return transport.Latest() }

// After continues after the frame with the given cursor.
func After(cursor uint64) Position { return transport.After(cursor) }
