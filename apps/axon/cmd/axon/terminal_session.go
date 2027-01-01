package main

import (
	"context"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

// A successful open transfers the connection to the terminal. Until accepted,
// the opener's goroutine owns cleanup, including on cancellation during boot.
type sessionOpener func(context.Context, sessionTarget) openedSession

type openedSession struct {
	client terminalSession
	hello  terminalapi.HelloResult
	err    error
}

func (r openedSession) discard() {
	if r.client != nil {
		_ = r.client.Close()
	}
}

// terminalSession is a connected, initialized session: what every backend
// serves. Calls can overlap. Each History call supplies an independent cursor
// for one bounded page load. Everything else is one of the optional
// capabilities below, which a backend offers by implementing its methods.
type terminalSession interface {
	History(context.Context) historySource

	Notifications() <-chan terminalapi.Notification
	Done() <-chan struct{}
	Err() error
	// Close drops the connection without a farewell.
	Close() error
	// Leave ends the terminal's use of the session as its connection requires,
	// in bounded time, and closes the connection.
	Leave()
	State(ctx context.Context) (terminalapi.StateResult, error)

	Prompt(ctx context.Context, text string, images []core.Image) error
	Abort(ctx context.Context, opID string) error
}

// steerControls takes input while an operation runs. done runs on the UI loop
// in notification order, not on a worker.
type steerControls interface {
	QueueInput(ctx context.Context, opID string, q core.QueuedMessage, done func(int64, error)) error
}

// queueControls also holds follow-ups and gives back what still waits, with
// done run like that of steerControls.
type queueControls interface {
	steerControls
	TakeQueuedInOrder(ctx context.Context, opID string, done func([]int64, []string, error)) error
}

// questionControls replies to questions the session asks.
type questionControls interface {
	Answer(ctx context.Context, questionID string, r core.Reply) error
	Dismiss(ctx context.Context, questionID string) error
	Back(ctx context.Context, questionID string, draft core.Reply) error
}

// asideControls answers side questions outside the conversation.
type asideControls interface {
	Aside(ctx context.Context, question string) (string, core.Usage, error)
}

// compactControls compacts the conversation.
type compactControls interface {
	Compact(ctx context.Context, instructions string) error
}

// contextControls reports what fills the context.
type contextControls interface {
	Context(ctx context.Context) (*client.ContextUsage, error)
}

type handoffControls interface {
	Handoff(ctx context.Context, instructions string, done func(terminalapi.HandoffResult, error)) error
}

// directoryControls changes the working directory.
type directoryControls interface {
	Directory(path string) (string, error)
}

// resultControls reads saved tool results.
type resultControls interface {
	ToolResult(ctx context.Context, callID string) (core.Block, *core.Message, error)
}

// modelControls lists and switches models.
type modelControls interface {
	ModelCatalog(ctx context.Context) (terminalapi.ModelCatalog, error)
	SetModel(ctx context.Context, model string) (terminalapi.ModelResult, error)
}

type scopedModelControls interface {
	SetScopedModels(ctx context.Context, marked []string) ([]string, error)
}

type modelRefreshControls interface {
	RefreshModels(ctx context.Context) error
}

// thinkingControls sets the thinking level.
type thinkingControls interface {
	SetThinking(ctx context.Context, thinking string) error
}

// readOnlyControls toggles read-only mode.
type readOnlyControls interface {
	SetReadOnly(ctx context.Context, readOnly bool) error
}

// agentLister lists subagents.
type agentLister interface {
	Agents(ctx context.Context) ([]terminalapi.HostedAgent, error)
}

// agentControls also stops them.
type agentControls interface {
	agentLister
	StopAgent(ctx context.Context, id string) error
}

// taskControls lists, stops, and reads background commands.
type taskControls interface {
	Tasks(ctx context.Context) ([]core.JobInfo, error)
	StopTask(ctx context.Context, id string) error
	TaskOutput(ctx context.Context, id string) (terminalapi.TaskOutputResult, error)
}

// mcpControls shows and acts on MCP servers.
type mcpControls interface {
	MCPStatus(ctx context.Context) (terminalapi.MCPStatus, error)
	ActOnMCP(ctx context.Context, name string, action terminalapi.MCPAction) (terminalapi.MCPStatus, error)
}

// offers reports whether s has capability T. Before the session connects,
// nothing is known to be missing.
func offers[T any](s terminalSession) bool {
	if s == nil {
		return true
	}
	_, ok := s.(T)
	return ok
}

// capability returns the session's capability T, or tells the user that the
// session does not support feature.
func capability[T any](a *attachUI, feature string) (T, bool) {
	c, ok := a.client.(T)
	if !ok {
		a.unsupported(feature)
	}
	return c, ok
}

func (a *attachUI) unsupported(feature string) {
	a.notice(tui.StyleDim, feature+" is not supported by this session.")
}
