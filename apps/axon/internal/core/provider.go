package core

import "github.com/cheetahbyte/soma/pkg/soma"

// ToolSpec describes a tool that can be offered to the model.
type ToolSpec = soma.ToolSpec

// Request contains the inputs for a model call.
type Request = soma.Request

// DeltaKind identifies the payload in a streaming update.
type DeltaKind = soma.DeltaKind

// Delta kinds identify the updates streamed by a model provider.
const (
	DeltaText     = soma.DeltaText
	DeltaThinking = soma.DeltaThinking
	DeltaToolCall = soma.DeltaToolCall
	DeltaNotice   = soma.DeltaNotice
)

// Delta is an update streamed by a model provider.
type Delta = soma.Delta

// Provider streams model responses.
type Provider = soma.Provider

// RunEnder is an optional interface for providers that need to clean up after a run.
type RunEnder = soma.RunEnder

// ConversationHolder is an optional interface for providers that retain conversation state.
type ConversationHolder = soma.ConversationHolder

// ErrorKind classifies a provider error.
type ErrorKind = soma.ErrorKind

// Provider error kinds classify failures returned by a model provider.
const (
	ErrRateLimit       = soma.ErrRateLimit
	ErrServer          = soma.ErrServer
	ErrContextOverflow = soma.ErrContextOverflow
	ErrAuth            = soma.ErrAuth
	ErrOther           = soma.ErrOther
	ErrNetwork         = soma.ErrNetwork
	ErrQuota           = soma.ErrQuota
)

// ProviderError describes a failure returned by a model provider.
type ProviderError = soma.ProviderError
