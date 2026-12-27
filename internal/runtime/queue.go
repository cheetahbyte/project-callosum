package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	// MaxQueuedMessageBytes is the longest queued message.
	MaxQueuedMessageBytes = history.MaxQueuedMessageBytes
	// QueuedRequestPrefix starts the request ID of a run that a queued
	// message started. Clients cannot use it.
	QueuedRequestPrefix = "queued/"

	queuePoll     = 250 * time.Millisecond
	queueMaxRetry = 5 * time.Second
)

// States of a queued message.
const (
	QueueQueued    = history.QueueQueued
	QueueHeld      = history.QueueHeld
	QueueStarted   = history.QueueStarted
	QueueDiscarded = history.QueueDiscarded
)

// Errors of the message queue. With ErrQueuedMessageStarted the returned
// message names the run to show instead.
var (
	ErrQueueNotHeld           = history.ErrQueueNotHeld
	ErrQueuedMessageNotFound  = history.ErrQueuedMessageNotFound
	ErrQueuedMessageStarted   = history.ErrQueuedMessageStarted
	ErrQueuedMessageDiscarded = history.ErrQueuedMessageDiscarded
	// ErrQueueDeferred leaves a queued message for a later try.
	ErrQueueDeferred = errors.New("the queued message cannot start yet")
)

type (
	// EnqueueRequest is a message for the turn after run AfterRunID, the run
	// the client showed as live. If it ended meanwhile, its outcome decides.
	EnqueueRequest struct {
		ConversationID, AfterRunID, Message, RequestID string
	}
	// QueuedMessage is a message a conversation accepted for a later turn.
	// HoldReason is set only while held: the outcome of the run before it
	// (cancelled, failed, incomplete, interrupted, stopped) or why its start
	// was refused. RunID is set once started.
	QueuedMessage struct {
		ID             string    `json:"id"`
		ConversationID string    `json:"conversation_id"`
		RequestID      string    `json:"request_id"`
		Message        string    `json:"message"`
		State          string    `json:"state"`
		HoldReason     string    `json:"hold_reason,omitempty"`
		RunID          string    `json:"run_id,omitempty"`
		CreatedAt      time.Time `json:"created_at"`
		UpdatedAt      time.Time `json:"updated_at"`
	}
	// QueueView is a conversation's queue in acceptance order, with started
	// and discarded messages. SendNowID is the first held message while it
	// can be released.
	QueueView struct {
		Version        int             `json:"version"`
		ConversationID string          `json:"conversation_id"`
		LiveRunID      string          `json:"live_run_id,omitempty"`
		SendNowID      string          `json:"send_now_id,omitempty"`
		Messages       []QueuedMessage `json:"messages"`
	}
)

// EnqueueMessage stores a message as the conversation's next turn after the
// messages before it. ServeQueue starts it; no client is needed. Resending a
// request ID reports the original message, also after an edit. Side chats,
// assistant chats and project agent chats are refused.
func (rt *Runtime) EnqueueMessage(ctx context.Context, req EnqueueRequest) (QueuedMessage, error) {
	if err := validQueued(req.Message); err != nil {
		return QueuedMessage{}, err
	}
	if req.RequestID == "" {
		req.RequestID = rand.Text()
	}
	if !ValidRequestID(req.RequestID) {
		return QueuedMessage{}, &inference.InputError{Field: "request", Message: "the request ID is invalid"}
	}
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		m, err := s.Enqueue(ctx, workspace, req.ConversationID, req.AfterRunID, req.Message, req.RequestID)
		if errors.Is(err, history.ErrQueueUnsupported) {
			err = &inference.InputError{Field: "conversation", Message: history.ErrQueueUnsupported.Error() + "; nothing was queued"}
		}
		return m, err
	})
}

// EditQueuedMessage replaces the text of a message that has not started.
func (rt *Runtime) EditQueuedMessage(ctx context.Context, conversationID, id, message string) (QueuedMessage, error) {
	if err := validQueued(message); err != nil {
		return QueuedMessage{}, err
	}
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		return s.EditQueued(ctx, workspace, conversationID, id, message)
	})
}

// DiscardQueuedMessage drops a message that has not started. Repeating it
// changes nothing.
func (rt *Runtime) DiscardQueuedMessage(ctx context.Context, conversationID, id string) (QueuedMessage, error) {
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		return s.DiscardQueued(ctx, workspace, conversationID, id)
	})
}

// ReleaseQueue lets the first held message start ("Send now"). Later
// messages wait for its run.
func (rt *Runtime) ReleaseQueue(ctx context.Context, conversationID, id string) (QueuedMessage, error) {
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		return s.ReleaseQueued(ctx, workspace, conversationID, id)
	})
}

// ReadQueue reads the queue of a conversation in this workspace.
func (rt *Runtime) ReadQueue(ctx context.Context, conversationID string) (QueueView, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return QueueView{}, err
	}
	defer func() { _ = store.Close() }()
	queue, err := store.ReadQueue(ctx, workspace, conversationID)
	if err != nil {
		return QueueView{}, err
	}
	view := QueueView{
		Version: ReadVersion, ConversationID: queue.ConversationID, LiveRunID: queue.LiveRunID,
		SendNowID: queue.Releasable, Messages: make([]QueuedMessage, len(queue.Messages)),
	}
	for i, m := range queue.Messages {
		view.Messages[i] = queuedMessage(m)
	}
	return view, nil
}

func (rt *Runtime) queueCall(ctx context.Context, call func(*history.Store, string) (history.QueuedMessage, error)) (QueuedMessage, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return QueuedMessage{}, err
	}
	defer func() { _ = store.Close() }()
	m, err := call(store, workspace)
	if m.ID == "" {
		return QueuedMessage{}, err
	}
	return queuedMessage(m), err
}

func validQueued(message string) error {
	if !validText(message, MaxQueuedMessageBytes) {
		return &inference.InputError{Field: "message", Message: "a queued message must be non-empty text of at most 16384 bytes; nothing was changed"}
	}
	return nil
}

func queuedMessage(m history.QueuedMessage) QueuedMessage {
	return QueuedMessage{
		ID: m.ID, ConversationID: m.ConversationID, RequestID: m.RequestID, Message: m.Content,
		State: m.State, HoldReason: m.HoldReason, RunID: m.RunID, CreatedAt: m.CreatedAt.UTC(), UpdatedAt: m.UpdatedAt.UTC(),
	}
}

// RunQueuedMessage runs m as its conversation's next turn. The message
// changes to started in the transaction that accepts the run, so it starts
// at most once.
func (rt *Runtime) RunQueuedMessage(ctx context.Context, m QueuedMessage, observe func(Event)) (inference.Result, error) {
	runner, err := rt.PlacedConversation(ctx, m.ConversationID)
	if errors.Is(err, ErrConversationNotFound) {
		runner, err = rt, nil
	}
	if err != nil {
		return inference.Result{}, err
	}
	return runner.Run(ctx, Request{
		Prompt: m.Message, Conversation: m.ConversationID, NextTurn: true, RequestID: QueuedRequestPrefix + m.ID,
		Model: inference.Config{Activity: true}, queuedMessageID: m.ID,
	}, observe)
}

// ServeQueue starts queued messages of this workspace, and of conversations
// it placed in other checkouts, until ctx ends, then waits for the starts it
// made. start performs one message and returns when its run ended, or with
// the error that refused it; nil runs it here. It wraps ErrQueueDeferred to
// try again later. Any other refusal holds the message.
func (rt *Runtime) ServeQueue(ctx context.Context, start func(context.Context, QueuedMessage) error) error {
	if start == nil {
		start = func(ctx context.Context, m QueuedMessage) error {
			_, err := rt.RunQueuedMessage(ctx, m, nil)
			return err
		}
	}
	d := &queueDispatcher{rt: rt, start: start, busy: map[string]bool{}, retry: map[string]queueRetry{}}
	defer d.wg.Wait()
	for ctx.Err() == nil {
		_ = d.watch(ctx) // opened again after a failed read
		sleepCheckIn(ctx, queuePoll)
	}
	return ctx.Err()
}

type queueRetry struct {
	at   time.Time
	wait time.Duration
}

type queueDispatcher struct {
	rt    *Runtime
	start func(context.Context, QueuedMessage) error
	wg    sync.WaitGroup
	mu    sync.Mutex
	busy  map[string]bool
	retry map[string]queueRetry
}

func (d *queueDispatcher) watch(ctx context.Context) error {
	store, workspace, err := d.rt.openHistory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	for ctx.Err() == nil {
		if err = d.pass(ctx, store, workspace); err != nil {
			return err
		}
		sleepCheckIn(ctx, queuePoll)
	}
	return ctx.Err()
}

func (d *queueDispatcher) pass(ctx context.Context, store *history.Store, workspace string) error {
	waiting, err := store.WaitingConversations(ctx)
	if err != nil {
		return err
	}
	for _, c := range waiting {
		if ctx.Err() != nil || !d.due(c.ID) {
			continue
		}
		_, choice, err := conversationPlacement(ctx, store, c.ID)
		if err != nil {
			continue
		}
		owner := c.Workspace
		if origin := placementOrigin(choice); origin != "" {
			owner = origin
		}
		if owner != workspace {
			continue
		}
		queue, err := store.ReadQueue(ctx, c.Workspace, c.ID)
		if err != nil {
			continue
		}
		for _, m := range queue.Messages {
			if m.ID == queue.Ready {
				d.dispatch(ctx, queuedMessage(m))
			}
		}
	}
	return nil
}

func (d *queueDispatcher) due(conversation string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.busy[conversation] && !time.Now().Before(d.retry[conversation].at)
}

func (d *queueDispatcher) dispatch(ctx context.Context, m QueuedMessage) {
	d.mu.Lock()
	d.busy[m.ConversationID] = true
	d.mu.Unlock()
	d.wg.Go(func() {
		err := d.start(ctx, m)
		deferred := err != nil && (ctx.Err() != nil || queueDeferred(err))
		if err != nil && !deferred {
			deferred = d.rt.holdQueued(ctx, m.ID, queueHoldReason(err)) != nil
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.busy, m.ConversationID)
		if !deferred {
			delete(d.retry, m.ConversationID)
			return
		}
		wait := min(max(2*d.retry[m.ConversationID].wait, queuePoll), queueMaxRetry)
		d.retry[m.ConversationID] = queueRetry{at: time.Now().Add(wait), wait: wait}
	})
}

// holdQueued changes nothing for a message whose run was accepted.
func (rt *Runtime) holdQueued(ctx context.Context, id, reason string) error {
	ctx, cancel := rt.bounded(ctx)
	defer cancel()
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.HoldQueued(ctx, id, reason)
}

// queueDeferred reports a refusal that passes by itself: another writer, a
// busy or failing store, or a message edited while it was starting.
func queueDeferred(err error) bool {
	for _, passing := range []error{
		ErrQueueDeferred, ErrWorkspaceBusy, ErrStoreFailed, history.ErrQueueChanged, history.ErrConflict, history.ErrBusy, history.ErrStorage,
		context.Canceled, context.DeadlineExceeded,
	} {
		if errors.Is(err, passing) {
			return true
		}
	}
	refused, ok := errors.AsType[*RefusalError](err)
	return ok && (refused.Reason == RefusedConversationLive || refused.Reason == RefusedDuplicate)
}

func queueHoldReason(err error) string {
	if refused, ok := errors.AsType[*RefusalError](err); ok {
		return string(refused.Reason)
	}
	if errors.Is(err, ErrWorkspaceRetired) {
		return "workspace_retired"
	}
	return "start_refused"
}
