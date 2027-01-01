package client

import (
	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

type (
	HostInfo          = wire.HostInfo
	StartRequest      = wire.StartRequest
	StartResponse     = wire.StartResponse
	SteerRequest      = wire.SteerRequest
	SteerResponse     = wire.SteerResponse
	Snapshot          = wire.Snapshot
	Frame             = wire.Frame
	Event             = wire.Event
	EventKind         = wire.EventKind
	Tool              = wire.Tool
	Request           = wire.Request
	Steering          = wire.Steering
	Diagnostic        = wire.Diagnostic
	RunActivity       = wire.RunActivity
	OperationActivity = wire.OperationActivity
	ToolResult        = wire.ToolResult
	Job               = wire.Job
	JobOutput         = wire.JobOutput
	StartJobRequest   = wire.StartJobRequest
	Status            = wire.Status
	Result            = wire.Result
	Usage             = wire.Usage
	Failure           = wire.Failure

	Error     = transport.Error
	ErrorCode = wire.ErrorCode
	Position  = transport.Position
	View      = transport.View
)

const AskUserTool = "ask_user"

const (
	EventStarted    = wire.EventStarted
	EventState      = wire.EventState
	EventText       = wire.EventText
	EventReasoning  = wire.EventReasoning
	EventRequest    = wire.EventRequest
	EventTool       = wire.EventTool
	EventSteering   = wire.EventSteering
	EventDiagnostic = wire.EventDiagnostic
	EventOutcome    = wire.EventOutcome
)

const (
	StatusActive   = wire.StatusActive
	StatusStopping = wire.StatusStopping
	StatusEnded    = wire.StatusEnded
)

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
	CodeQueueUnavailable     = wire.CodeQueueUnavailable
	CodeUnknownJob           = wire.CodeUnknownJob
)

var (
	ErrUnavailable  = transport.ErrUnavailable
	ErrDisconnected = transport.ErrDisconnected
	ErrProtocol     = transport.ErrProtocol
)

func IsCode(err error, code ErrorCode) bool { return transport.IsCode(err, code) }

func Latest() Position { return transport.Latest() }

func After(cursor uint64) Position { return transport.After(cursor) }
