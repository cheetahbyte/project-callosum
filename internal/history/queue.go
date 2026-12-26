package history

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

// Queued message states. Only queued, started and discarded are stored: held
// is derived from the run a message waits for, so that a run's outcome and
// the hold it causes can never disagree.
const (
	QueueQueued    = "queued"
	QueueHeld      = "held"
	QueueStarted   = "started"
	QueueDiscarded = "discarded"
)

// MaxQueuedMessageBytes is the longest queued message.
const MaxQueuedMessageBytes = 16384

// Errors of the message queue.
var (
	ErrQueuePending           = errors.New("messages are queued for this conversation; queue this one too or send the held one now")
	ErrQueueChanged           = errors.New("the queued message changed or cannot start yet")
	ErrQueueNotHeld           = errors.New("only the first held message can be sent now")
	ErrQueueUnsupported       = errors.New("only ordinary conversations queue messages, not side chats, assistant chats or project agent chats")
	ErrQueuedMessageNotFound  = errors.New("no queued message with that ID in this conversation")
	ErrQueuedMessageStarted   = errors.New("the queued message already started")
	ErrQueuedMessageDiscarded = errors.New("the queued message was discarded")
)

// QueuedMessage is one accepted message of a conversation's queue.
type QueuedMessage struct {
	ID, ConversationID, RequestID, Content string
	State, HoldReason, RunID               string
	CreatedAt, UpdatedAt                   time.Time
}

// Queue is a conversation's messages in acceptance order. LiveRunID is its
// live run, if any. Ready is the message that can start now and Releasable
// the held one that can be released, each as an ID or empty.
type Queue struct {
	ConversationID, LiveRunID string
	Ready, Releasable         string
	Messages                  []QueuedMessage
	latest                    string
}

// WaitingConversation is a conversation with unsettled queued messages.
type WaitingConversation struct{ ID, Workspace string }

// Enqueue accepts message to follow run afterRun of conversation id, which
// may have ended meanwhile. A resent request reports the original record.
func (s *Store) Enqueue(ctx context.Context, workspace, id, afterRun, message, requestID string) (QueuedMessage, error) {
	if requestID == "" || !isLabel(requestID) || message == "" || len(message) > MaxQueuedMessageBytes {
		return QueuedMessage{}, fmt.Errorf("history: invalid queued message: %w", ErrInvalid)
	}
	requestID = requestid.Key(ctx, requestID)
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return QueuedMessage{}, err
	}
	var saved string
	err = s.writeTx(ctx, "queue message", func(q *sqldb.Queries, now int64) error {
		rows, readErr := q.QueuedMessageRequest(ctx, requestID)
		if readErr != nil {
			return readErr
		}
		if len(rows) == 0 {
			saved = s.newID()
			return insertQueued(ctx, q, sqldb.InsertQueuedMessageParams{
				ID: saved, ConversationID: id, RequestID: requestID, AfterRunID: afterRun, Content: message, Now: now,
			})
		}
		if rows[0].ConversationID != id || rows[0].Submitted != message {
			return refuse(reused())
		}
		saved = rows[0].ID
		return nil
	})
	if err != nil {
		return QueuedMessage{}, err
	}
	return s.queued(ctx, id, saved)
}

func insertQueued(ctx context.Context, q *sqldb.Queries, m sqldb.InsertQueuedMessageParams) error {
	used, err := otherRequest(ctx, q, m.RequestID)
	if err != nil {
		return err
	}
	if used {
		return refuse(reused())
	}
	if err = queueable(ctx, q, m.ConversationID); err != nil {
		return err
	}
	run, err := q.SideTarget(ctx, m.AfterRunID)
	if noRows(err) || err == nil && run.ConversationID != m.ConversationID {
		return refuse(fmt.Errorf("history: %w", ErrRunNotFound))
	}
	if err != nil {
		return err
	}
	reason, err := lateHold(ctx, q, m.ConversationID, m.AfterRunID)
	if err != nil {
		return err
	}
	if err = q.InsertQueuedMessage(ctx, m); err != nil || reason == "" {
		return err
	}
	_, err = q.HoldQueuedMessage(ctx, sqldb.HoldQueuedMessageParams{HoldReason: reason, UpdatedAt: m.Now, ID: m.ID})
	return err
}

// lateHold is why the first message of a queue is held although the
// conversation went on: the run it was written for did not complete.
func lateHold(ctx context.Context, q *sqldb.Queries, id, afterRun string) (string, error) {
	next, err := q.NextQueuedMessage(ctx, id)
	if err != nil || len(next) > 0 {
		return "", err
	}
	latest, err := q.LatestRun(ctx, id)
	if err != nil || latest[0] == afterRun {
		return "", err
	}
	outcome, err := queueOutcome(ctx, q, afterRun)
	if err != nil || outcome == "completed" {
		return "", err
	}
	return outcome, nil
}

// queueable refuses conversations whose turns need a route that a queued
// message does not record.
func queueable(ctx context.Context, q *sqldb.Queries, id string) error {
	side, err := readSideChat(ctx, q, id)
	if err != nil {
		return err
	}
	held, err := q.ConversationHolder(ctx, nullString(id))
	if err != nil {
		return err
	}
	_, err = q.AssistantChatOwner(ctx, id)
	if err != nil && !noRows(err) {
		return err
	}
	if side.run != "" || len(held) > 0 || err == nil {
		return refuse(fmt.Errorf("history: %w", ErrQueueUnsupported))
	}
	return nil
}

// ReadQueue returns the queue of conversation id with derived states.
func (s *Store) ReadQueue(ctx context.Context, workspace, id string) (Queue, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return Queue{}, err
	}
	return s.readQueue(ctx, id)
}

// readQueue probes the conversation lock before and, for a run that seems
// dead, after reading: a run is accepted and settled under the lock, so only
// a lock free at both times proves that its owner is gone.
func (s *Store) readQueue(ctx context.Context, id string) (Queue, error) {
	for {
		owned, err := s.live(id)
		if err != nil {
			return Queue{}, err
		}
		out, unfinished, err := s.readQueueAs(ctx, id, owned)
		if err != nil || owned || !unfinished {
			return out, err
		}
		if owned, err = s.live(id); err != nil || !owned {
			return out, err
		}
	}
}

func (s *Store) readQueueAs(ctx context.Context, id string, owned bool) (Queue, bool, error) {
	out, unfinished := Queue{ConversationID: id, Messages: []QueuedMessage{}}, false
	err := s.readTx(ctx, "read queue", func(q *sqldb.Queries) error {
		rows, err := q.QueuedMessages(ctx, id)
		if err != nil {
			return err
		}
		latest, outcome, err := latestOutcome(ctx, q, id)
		if err != nil {
			return err
		}
		out.latest = latest
		unfinished = outcome == OutcomeUnfinished
		if unfinished && owned {
			out.LiveRunID = latest
		}
		out.fill(rows, outcome, owned)
		return nil
	})
	return out, unfinished, err
}

// fill derives the states of rows from the outcome of the latest run and
// from whether a writer owns the conversation.
func (out *Queue) fill(rows []sqldb.QueuedMessage, outcome string, owned bool) {
	after := ""
	switch {
	case outcome == OutcomeUnfinished && owned:
	case outcome == OutcomeUnfinished:
		after = "interrupted"
	case outcome != "completed":
		after = outcome
	}
	first, refused := true, ""
	for _, r := range rows {
		m := queuedMessage(r)
		if r.State != QueueQueued {
			out.Messages = append(out.Messages, m)
			continue
		}
		reason := cmp.Or(after, refused)
		if first {
			reason = holdReason(r, out.latest, after)
			if after == "" {
				refused = reason
			}
			if !owned && reason == "" {
				out.Ready = m.ID
			} else if !owned {
				out.Releasable = m.ID
			}
			first = false
		}
		if reason != "" {
			m.State, m.HoldReason = QueueHeld, reason
		}
		out.Messages = append(out.Messages, m)
	}
}

// holdReason says why the first waiting message is held, where after is what
// the run before it causes. A release lifts both for that run only.
func holdReason(m sqldb.QueuedMessage, latest, after string) string {
	if m.ReleasedAfter == latest {
		return ""
	}
	return cmp.Or(m.HoldReason, after)
}

func (s *Store) readTx(ctx context.Context, op string, fn func(*sqldb.Queries) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return storageError(op, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return storageError(op, err)
	}
	return nil
}

func noRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

func latestOutcome(ctx context.Context, q *sqldb.Queries, id string) (run, outcome string, err error) {
	latest, err := q.LatestRun(ctx, id)
	if err != nil || len(latest) == 0 {
		return "", "", err
	}
	outcome, err = queueOutcome(ctx, q, latest[0])
	return latest[0], outcome, err
}

func queueOutcome(ctx context.Context, q *sqldb.Queries, run string) (string, error) {
	r, err := q.SideTarget(ctx, run)
	if noRows(err) {
		return "", nil // recorded before work history: nothing can be queued
	}
	if err != nil {
		return "", err
	}
	if r.Outcome.Valid {
		return r.Outcome.String, nil
	}
	rec, err := q.GetRecovery(ctx, run)
	if err != nil {
		return "", err
	}
	if len(rec) > 0 {
		return rec[0].Disposition, nil
	}
	return OutcomeUnfinished, nil
}

// EditQueued replaces the text of a message that has not started.
func (s *Store) EditQueued(ctx context.Context, workspace, conversation, id, message string) (QueuedMessage, error) {
	if message == "" || len(message) > MaxQueuedMessageBytes {
		return QueuedMessage{}, fmt.Errorf("history: invalid queued message: %w", ErrInvalid)
	}
	return s.changeQueued(ctx, workspace, conversation, id, func(q *sqldb.Queries, m sqldb.QueuedMessage, now int64) error {
		if m.State == QueueDiscarded {
			return refuse(fmt.Errorf("history: %w", ErrQueuedMessageDiscarded))
		}
		_, err := q.EditQueuedMessage(ctx, sqldb.EditQueuedMessageParams{Content: message, UpdatedAt: now, ID: m.ID})
		return err
	})
}

// DiscardQueued drops a message that has not started. The others keep their
// order and stay held if they were.
func (s *Store) DiscardQueued(ctx context.Context, workspace, conversation, id string) (QueuedMessage, error) {
	return s.changeQueued(ctx, workspace, conversation, id, func(q *sqldb.Queries, m sqldb.QueuedMessage, now int64) error {
		if m.State == QueueDiscarded {
			return nil
		}
		next, err := q.NextQueuedMessage(ctx, m.ConversationID)
		if err != nil {
			return err
		}
		if _, err = q.DiscardQueuedMessage(ctx, sqldb.DiscardQueuedMessageParams{UpdatedAt: now, ID: m.ID}); err != nil {
			return err
		}
		if m.HoldReason == "" || next[0].ID != m.ID {
			return nil
		}
		// The start was refused, not the message alone: hold its successor.
		if next, err = q.NextQueuedMessage(ctx, m.ConversationID); err != nil || len(next) == 0 {
			return err
		}
		_, err = q.HoldQueuedMessage(ctx, sqldb.HoldQueuedMessageParams{HoldReason: m.HoldReason, UpdatedAt: now, ID: next[0].ID})
		return err
	})
}

// ReleaseQueued lets the first held message start although the run before it
// did not complete. It holds only for that run.
func (s *Store) ReleaseQueued(ctx context.Context, workspace, conversation, id string) (QueuedMessage, error) {
	queue, err := s.ReadQueue(ctx, workspace, conversation)
	if err != nil {
		return QueuedMessage{}, err
	}
	return s.changeQueued(ctx, workspace, conversation, id, func(q *sqldb.Queries, m sqldb.QueuedMessage, now int64) error {
		latest, _, err := latestOutcome(ctx, q, m.ConversationID)
		if err != nil {
			return err
		}
		if m.State == QueueQueued && m.ReleasedAfter == latest {
			return nil
		}
		if queue.Releasable != m.ID || queue.latest != latest {
			return refuse(fmt.Errorf("history: %w", ErrQueueNotHeld))
		}
		_, err = q.ReleaseQueuedMessage(ctx, sqldb.ReleaseQueuedMessageParams{ReleasedAfter: latest, UpdatedAt: now, ID: m.ID})
		return err
	})
}

// HoldQueued holds a message whose start was refused.
func (s *Store) HoldQueued(ctx context.Context, id, reason string) error {
	return s.writeTx(ctx, "hold queued message", func(q *sqldb.Queries, now int64) error {
		_, err := q.HoldQueuedMessage(ctx, sqldb.HoldQueuedMessageParams{HoldReason: reason, UpdatedAt: now, ID: id})
		return err
	})
}

// changeQueued applies change to a message of conversation. A started one is
// returned with its run and ErrQueuedMessageStarted.
func (s *Store) changeQueued(ctx context.Context, workspace, conversation, id string, change func(*sqldb.Queries, sqldb.QueuedMessage, int64) error) (QueuedMessage, error) {
	conversation, err := s.resolve(ctx, workspace, conversation)
	if err != nil {
		return QueuedMessage{}, err
	}
	err = s.writeTx(ctx, "change queued message", func(q *sqldb.Queries, now int64) error {
		rows, readErr := q.QueuedMessages(ctx, conversation)
		if readErr != nil {
			return readErr
		}
		for _, r := range rows {
			if r.ID != id {
				continue
			}
			if r.State == QueueStarted {
				return refuse(fmt.Errorf("history: %w", ErrQueuedMessageStarted))
			}
			return change(q, r, now)
		}
		return refuse(fmt.Errorf("history: %w", ErrQueuedMessageNotFound))
	})
	if err != nil && !errors.Is(err, ErrQueuedMessageStarted) && !errors.Is(err, ErrQueuedMessageDiscarded) {
		return QueuedMessage{}, err
	}
	m, readErr := s.queued(ctx, conversation, id)
	return m, errors.Join(err, readErr)
}

func (s *Store) queued(ctx context.Context, conversation, id string) (QueuedMessage, error) {
	queue, err := s.readQueue(ctx, conversation)
	if err != nil {
		return QueuedMessage{}, err
	}
	for _, m := range queue.Messages {
		if m.ID == id {
			return m, nil
		}
	}
	return QueuedMessage{}, fmt.Errorf("history: %w", ErrQueuedMessageNotFound)
}

// WaitingConversations lists the conversations with unsettled messages.
func (s *Store) WaitingConversations(ctx context.Context) ([]WaitingConversation, error) {
	rows, err := s.q.WaitingConversations(ctx)
	if err != nil {
		return nil, storageError("read queues", err)
	}
	out := make([]WaitingConversation, len(rows))
	for i, r := range rows {
		out[i] = WaitingConversation{ID: r.ConversationID, Workspace: r.Workspace}
	}
	return out, nil
}

// startQueued marks message id started by the turn, in its acceptance
// transaction, under the conversation lock and after dead runs were
// recovered. Only the first waiting message can start, and only after a
// completed run or its release. A blank id changes nothing: the schema
// refuses that turn while messages wait.
func (p *Pending) startQueued(ctx context.Context, q *sqldb.Queries, prompt, id string, now int64) error {
	if id == "" {
		return nil
	}
	next, err := q.NextQueuedMessage(ctx, p.ID)
	if err != nil {
		return err
	}
	if len(next) == 0 || next[0].ID != id || next[0].Content != prompt {
		return refuse(fmt.Errorf("history: %w", ErrQueueChanged))
	}
	if err = queueable(ctx, q, p.ID); err != nil {
		return err
	}
	latest, outcome, err := latestOutcome(ctx, q, p.ID)
	if err != nil {
		return err
	}
	if outcome == "completed" {
		outcome = ""
	}
	if holdReason(next[0], latest, outcome) != "" {
		return refuse(fmt.Errorf("history: %w", ErrQueueChanged))
	}
	_, err = q.StartQueuedMessage(ctx, sqldb.StartQueuedMessageParams{RunID: nullString(p.RunID), UpdatedAt: now, ID: id})
	return err
}

func refusedByQueue(err error) bool {
	se, ok := errors.AsType[*sqlite.Error](err)
	return ok && se.Code() == sqliteConstraintTrigger && strings.Contains(se.Error(), "callosum: messages queued")
}

func queuedMessage(r sqldb.QueuedMessage) QueuedMessage {
	return QueuedMessage{
		ID: r.ID, ConversationID: r.ConversationID, RequestID: requestid.Display(r.RequestID), Content: r.Content,
		State: r.State, RunID: r.RunID.String, CreatedAt: time.Unix(0, r.CreatedAt), UpdatedAt: time.Unix(0, r.UpdatedAt),
	}
}
