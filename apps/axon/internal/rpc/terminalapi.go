package rpc

import "github.com/cheetahbyte/axon/internal/terminalapi"

// The values a terminal sees belong to terminalapi; the protocol sends or
// decodes into them directly.
type (
	// StateResult is terminalapi.StateResult.
	StateResult = terminalapi.StateResult
	// RuntimeState is terminalapi.RuntimeState.
	RuntimeState = terminalapi.RuntimeState
	// HelloResult is terminalapi.HelloResult.
	HelloResult = terminalapi.HelloResult
	// ClientInfo is terminalapi.ClientInfo.
	ClientInfo = terminalapi.ClientInfo
	// Work is terminalapi.Work.
	Work = terminalapi.Work
	// LiveState is terminalapi.LiveState.
	LiveState = terminalapi.LiveState
	// LiveToolCall is terminalapi.LiveToolCall.
	LiveToolCall = terminalapi.LiveToolCall
	// SlashCommand is terminalapi.SlashCommand.
	SlashCommand = terminalapi.SlashCommand
	// Notification is terminalapi.Notification.
	Notification = terminalapi.Notification
	// OperationStarted is terminalapi.OperationStarted.
	OperationStarted = terminalapi.OperationStarted
	// OperationFinished is terminalapi.OperationFinished.
	OperationFinished = terminalapi.OperationFinished
	// QuestionEvent is terminalapi.QuestionEvent.
	QuestionEvent = terminalapi.QuestionEvent
	// QuestionClosed is terminalapi.QuestionClosed.
	QuestionClosed = terminalapi.QuestionClosed
	// StateChangedEvent is terminalapi.StateChangedEvent.
	StateChangedEvent = terminalapi.StateChangedEvent
	// DetachedEvent is terminalapi.DetachedEvent.
	DetachedEvent = terminalapi.DetachedEvent
	// PreviewRequestEvent is terminalapi.PreviewRequestEvent.
	PreviewRequestEvent = terminalapi.PreviewRequestEvent
	// ContextResult is terminalapi.ContextResult.
	ContextResult = terminalapi.ContextResult
	// ContextCategory is terminalapi.ContextCategory.
	ContextCategory = terminalapi.ContextCategory
	// ContextUsage is terminalapi.ContextUsage.
	ContextUsage = terminalapi.ContextUsage
	// HandoffResult is terminalapi.HandoffResult.
	HandoffResult = terminalapi.HandoffResult
	// ModelResult is terminalapi.ModelResult.
	ModelResult = terminalapi.ModelResult
	// ModelDetail is terminalapi.ModelDetail.
	ModelDetail = terminalapi.ModelDetail
	// ModelCatalog is terminalapi.ModelCatalog.
	ModelCatalog = terminalapi.ModelCatalog
	// HostedAgent is terminalapi.HostedAgent.
	HostedAgent = terminalapi.HostedAgent
	// TaskOutputResult is terminalapi.TaskOutputResult.
	TaskOutputResult = terminalapi.TaskOutputResult
	// MCPStatus is terminalapi.MCPStatus.
	MCPStatus = terminalapi.MCPStatus
	// MCPServer is terminalapi.MCPServer.
	MCPServer = terminalapi.MCPServer
	// MCPConnectionStatus is terminalapi.MCPConnectionStatus.
	MCPConnectionStatus = terminalapi.MCPConnectionStatus
	// MCPAction is terminalapi.MCPAction.
	MCPAction = terminalapi.MCPAction
	// Error is terminalapi.Error.
	Error = terminalapi.Error
)

// The MCP statuses and actions, as terminalapi defines them.
const (
	MCPOff                = terminalapi.MCPOff
	MCPConfiguredDisabled = terminalapi.MCPConfiguredDisabled
	MCPTokenRejected      = terminalapi.MCPTokenRejected
	MCPHeaderRejected     = terminalapi.MCPHeaderRejected
	MCPLoginRequired      = terminalapi.MCPLoginRequired
	MCPTimedOut           = terminalapi.MCPTimedOut
	MCPFailed             = terminalapi.MCPFailed
	MCPConnected          = terminalapi.MCPConnected
	MCPDisconnected       = terminalapi.MCPDisconnected
	MCPReconnect          = terminalapi.MCPReconnect
	MCPDisable            = terminalapi.MCPDisable
	MCPEnable             = terminalapi.MCPEnable
	MCPLogin              = terminalapi.MCPLogin
)
