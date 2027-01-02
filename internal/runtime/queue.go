package runtime

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/dirwatch"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	MaxQueuedMessageBytes = history.MaxQueuedMessageBytes
	QueuedRequestPrefix   = "queued/"

	queuePoll     = 250 * time.Millisecond
	queueMaxRetry = 5 * time.Second
)

const (
	QueueQueued    = history.QueueQueued
	QueueHeld      = history.QueueHeld
	QueueStarted   = history.QueueStarted
	QueueDiscarded = history.QueueDiscarded
)

var (
	ErrQueueNotHeld           = history.ErrQueueNotHeld
	ErrQueuedMessageNotFound  = history.ErrQueuedMessageNotFound
	ErrQueuedMessageStarted   = history.ErrQueuedMessageStarted
	ErrQueuedMessageDiscarded = history.ErrQueuedMessageDiscarded
	ErrQueueDeferred          = errors.New("the queued message cannot start yet")
)

type (
	EnqueueRequest struct {
		ConversationID, AfterRunID, Message, RequestID string
		Settings                                       QueueSettings
		notification                                   bool
	}
	QueueSettings struct {
		Upstream    string   `json:"upstream,omitempty"`
		Model       string   `json:"model,omitempty"`
		Effort      string   `json:"effort,omitempty"`
		Skills      []string `json:"skills,omitempty"`
		Attachments []string `json:"attachments,omitempty"`
		MCPServers  []string `json:"mcp_servers,omitempty"`
		Retain      bool     `json:"retain,omitempty"`
		Detail      bool     `json:"detail,omitempty"`
		Questions   bool     `json:"questions,omitempty"`
		ReadOnly    bool     `json:"read_only,omitempty"`
		Background  bool     `json:"background,omitempty"`
	}
	QueuedMessage struct {
		ID             string    `json:"id"`
		ConversationID string    `json:"conversation_id"`
		RequestID      string    `json:"request_id"`
		Message        string    `json:"message"`
		Notification   bool      `json:"notification,omitempty"`
		State          string    `json:"state"`
		HoldReason     string    `json:"hold_reason,omitempty"`
		RunID          string    `json:"run_id,omitempty"`
		CreatedAt      time.Time `json:"created_at"`
		UpdatedAt      time.Time `json:"updated_at"`
		settings       string
	}
	QueueView struct {
		Version        int             `json:"version"`
		ConversationID string          `json:"conversation_id"`
		LiveRunID      string          `json:"live_run_id,omitempty"`
		SendNowID      string          `json:"send_now_id,omitempty"`
		Messages       []QueuedMessage `json:"messages"`
	}
)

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
	settings, err := req.Settings.encode()
	if err != nil {
		return QueuedMessage{}, err
	}
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		enqueue := s.EnqueueWith
		if req.notification {
			enqueue = s.EnqueueNotification
		}
		m, err := enqueue(ctx, workspace, req.ConversationID, req.AfterRunID, req.Message, req.RequestID, settings)
		if errors.Is(err, history.ErrQueueUnsupported) {
			err = &inference.InputError{Field: "conversation", Message: history.ErrQueueUnsupported.Error() + "; nothing was queued"}
		}
		return m, err
	})
}

func (rt *Runtime) EditQueuedMessage(ctx context.Context, conversationID, id, message string) (QueuedMessage, error) {
	if err := validQueued(message); err != nil {
		return QueuedMessage{}, err
	}
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		return s.EditQueued(ctx, workspace, conversationID, id, message)
	})
}

func (rt *Runtime) DiscardQueuedMessage(ctx context.Context, conversationID, id string) (QueuedMessage, error) {
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		return s.DiscardQueued(ctx, workspace, conversationID, id)
	})
}

func (rt *Runtime) ReleaseQueue(ctx context.Context, conversationID, id string) (QueuedMessage, error) {
	return rt.queueCall(ctx, func(s *history.Store, workspace string) (history.QueuedMessage, error) {
		return s.ReleaseQueued(ctx, workspace, conversationID, id)
	})
}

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
	if err == nil {
		rt.wakeQueue()
	}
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
		ID: m.ID, ConversationID: m.ConversationID, RequestID: m.RequestID, Message: m.Content, Notification: m.Notification,
		State: m.State, HoldReason: m.HoldReason, RunID: m.RunID, CreatedAt: m.CreatedAt.UTC(), UpdatedAt: m.UpdatedAt.UTC(), settings: m.Settings,
	}
}

func (rt *Runtime) RunQueuedMessage(ctx context.Context, m QueuedMessage, observe func(Event)) (inference.Result, error) {
	runner, err := rt.PlacedConversation(ctx, m.ConversationID)
	if errors.Is(err, ErrConversationNotFound) {
		runner, err = rt, nil
	}
	if err != nil {
		return inference.Result{}, err
	}
	req, err := m.request()
	if err != nil {
		return inference.Result{}, err
	}
	return runner.Run(ctx, req, observe)
}

func (s QueueSettings) encode() (string, error) {
	probe := s.request()
	probe.Prompt, probe.Conversation, probe.NextTurn = "queued", "queued", true
	if _, err := probe.normalize(); err != nil {
		return "", err
	}
	data, err := json.Marshal(s)
	if err != nil || string(data) == "{}" {
		return "", err
	}
	return string(data), nil
}

func (s QueueSettings) request() Request {
	return Request{
		Model:  inference.Config{Upstream: s.Upstream, Model: s.Model, Effort: s.Effort, Activity: true, Detail: s.Detail},
		Skills: s.Skills, Attachments: s.Attachments, MCPServers: s.MCPServers,
		Retain: s.Retain, Questions: s.Questions, ReadOnly: s.ReadOnly, Background: s.Background,
	}
}

func (m QueuedMessage) request() (Request, error) {
	var s QueueSettings
	if m.settings != "" {
		if err := json.Unmarshal([]byte(m.settings), &s); err != nil {
			return Request{}, &inference.InputError{Field: "queue", Message: "the queued message has unreadable settings"}
		}
	}
	req := s.request()
	req.Prompt, req.Conversation, req.NextTurn = m.Message, m.ConversationID, true
	req.RequestID, req.queuedMessageID = QueuedRequestPrefix+m.ID, m.ID
	return req, nil
}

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
		_ = d.watch(ctx)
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
	for ctx.Err() == nil {
		active, err := d.runPass(ctx)
		if err != nil {
			return err
		}
		if active {
			sleepCheckIn(ctx, queuePoll)
			continue
		}
		if !d.waitIdle(ctx) {
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (d *queueDispatcher) runPass(ctx context.Context) (bool, error) {
	store, workspace, err := d.rt.openHistory(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = store.Close() }()
	return d.pass(ctx, store, workspace)
}

func (d *queueDispatcher) waitIdle(ctx context.Context) bool {
	watchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var dirChanges <-chan struct{}
	var ok bool
	if dir := d.rt.opt.DataDir; dir != "" {
		dirChanges, ok = dirwatch.Watch(
			watchCtx,
			dir,
			filepath.Join(dir, "history.db"),
			filepath.Join(dir, "history.db-wal"),
		)
	}
	if !ok {
		sleepCheckIn(ctx, queuePoll)
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-d.rt.queueWake:
		return true
	case <-dirChanges:
		return true
	}
}

func (d *queueDispatcher) hasBusyOrRetry() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.busy) > 0 || len(d.retry) > 0
}

func (d *queueDispatcher) pass(ctx context.Context, store *history.Store, workspace string) (bool, error) {
	waiting, err := store.WaitingConversations(ctx)
	if err != nil {
		return false, err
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
	return len(waiting) > 0 || d.hasBusyOrRetry(), nil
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
