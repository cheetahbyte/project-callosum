package core

import "github.com/cheetahbyte/soma/pkg/soma"

// Role identifies the author of a conversation message.
type Role = soma.Role

// Message roles identify who produced a message.
const (
	RoleUser      = soma.RoleUser
	RoleAssistant = soma.RoleAssistant
	RoleTool      = soma.RoleTool
)

// Block types identify the content that a message block carries.
const (
	BlockText     = soma.BlockText
	BlockThinking = soma.BlockThinking
	BlockToolCall = soma.BlockToolCall
	BlockImage    = soma.BlockImage
)

// Block is one part of a conversation message.
type Block = soma.Block

// Usage records the tokens consumed by a model response.
type Usage = soma.Usage

// StopReason describes why the model stopped generating a response.
type StopReason = soma.StopReason

// Stop reasons describe how model generation ended.
const (
	StopEnd       = soma.StopEnd
	StopToolCalls = soma.StopToolCalls
	StopLength    = soma.StopLength
	StopAborted   = soma.StopAborted
	StopError     = soma.StopError
)

// Message is a conversation entry with a role and content blocks.
type Message = soma.Message

const (
	DeltaText     = soma.DeltaText
	DeltaThinking = soma.DeltaThinking
	DeltaToolCall = soma.DeltaToolCall
	DeltaNotice   = soma.DeltaNotice
)

type Delta = soma.Delta
