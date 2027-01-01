package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

const MaxSteeringBytes = 16384

const (
	SteeringPending     = "pending"
	SteeringDelivered   = "delivered"
	SteeringUndelivered = "undelivered"
)

const (
	SideQuestion = "question"
	SideFollowUp = "follow_up"
)

var (
	ErrSteered   = errors.New("steering is pending for this run; the call was not started")
	ErrFinishing = errors.New("the run is finishing: its final reply was accepted, so it takes no more steering")
)

type Steering struct {
	ID, RunID string
	Seq       int
	State     string
	RequestID string
	Content   string

	Notification bool
}

type SteerReceipt struct {
	Steering
	ConversationID    string
	Duplicate         bool
	InFlight          string
	OperationID, Tool string
}

func steeringState(delivered sql.NullString, ended bool) string {
	switch {
	case delivered.Valid:
		return SteeringDelivered
	case ended:
		return SteeringUndelivered
	}
	return SteeringPending
}

func (s *Store) Steer(ctx context.Context, workspace, runID, message, requestID string) (SteerReceipt, error) {
	return s.acceptSteering(ctx, workspace, runID, message, requestID, false)
}

func (s *Store) Notify(ctx context.Context, workspace, runID, message, requestID string) (SteerReceipt, error) {
	return s.acceptSteering(ctx, workspace, runID, message, requestID, true)
}

func (s *Store) acceptSteering(ctx context.Context, workspace, runID, message, requestID string, notification bool) (SteerReceipt, error) {
	switch {
	case workspace == "":
		return SteerReceipt{}, fmt.Errorf("history: no workspace: %w", ErrInvalid)
	case strings.TrimSpace(message) == "" || len(message) > MaxSteeringBytes || !utf8.ValidString(message):
		return SteerReceipt{}, fmt.Errorf("history: a steering message must be non-empty text of at most %d bytes: %w", MaxSteeringBytes, ErrInvalid)
	case requestID == "" || !isLabel(requestID):
		return SteerReceipt{}, fmt.Errorf("history: invalid request ID: %w", ErrInvalid)
	}
	requestID = requestid.Key(ctx, requestID)
	if err := s.poisoned(); err != nil {
		return SteerReceipt{}, err
	}
	if err := ctx.Err(); err != nil {
		return SteerReceipt{}, fmt.Errorf("history: %w", err)
	}
	id, err := s.resolveRun(ctx, runID)
	if err != nil {
		return SteerReceipt{}, err
	}
	dup, err := steerDuplicate(ctx, s.q, id, message, requestID)
	if err != nil && !errors.Is(err, ErrInvalid) {
		return SteerReceipt{}, storageError("check request ID", err)
	}
	if err != nil || dup != nil {
		return derefReceipt(dup), err
	}
	if err = s.steerTarget(ctx, workspace, id); err != nil {
		return SteerReceipt{}, err
	}
	var rec SteerReceipt
	err = s.writeTx(ctx, "record steering", func(q *sqldb.Queries, now int64) error {
		again, dupErr := steerDuplicate(ctx, q, id, message, requestID)
		if dupErr != nil || again != nil {
			rec = derefReceipt(again)
			return dupErr
		}
		t, readErr := q.SideTarget(ctx, id)
		if readErr != nil {
			return readErr
		}
		if refused := steerable(t); refused != nil {
			return refuse(refused)
		}
		seq, seqErr := q.NextSteeringSeq(ctx, id)
		if seqErr != nil {
			return seqErr
		}
		rec = SteerReceipt{
			Steering:       Steering{ID: randomID(), RunID: id, Seq: int(seq), State: SteeringPending, Content: message, Notification: notification},
			ConversationID: t.ConversationID, InFlight: "none",
		}
		if insertErr := q.InsertSteering(ctx, sqldb.InsertSteeringParams{
			ID: rec.ID, RunID: id, Seq: seq, Content: message, ClientRequestID: requestID, AcceptedAt: now, Notification: boolInt(notification),
		}); insertErr != nil {
			return insertErr
		}
		return inFlight(ctx, q, &rec)
	})
	if err != nil {
		return SteerReceipt{}, err
	}
	return rec, nil
}

func (s *Store) steerTarget(ctx context.Context, workspace, run string) error {
	t, err := s.q.SideTarget(ctx, run)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("history: %w", ErrNoWorkHistory)
	case err != nil:
		return storageError("read run", err)
	case t.Workspace != workspace:
		// An assistant's main chat belongs to no workspace of the user.
		owner, ownerErr := s.AssistantChatOwner(ctx, t.ConversationID)
		if ownerErr != nil {
			return ownerErr
		}
		if owner == "" {
			return fmt.Errorf("history: %w", ErrRunWorkspace)
		}
	}
	if err = steerable(t); err != nil {
		return err
	}
	live, err := s.live(t.ConversationID)
	if err != nil {
		return err
	}
	if !live {
		return fmt.Errorf("history: %w", ErrNotActive)
	}
	return nil
}

func derefReceipt(r *SteerReceipt) SteerReceipt {
	if r == nil {
		return SteerReceipt{}
	}
	return *r
}

func steerable(t sqldb.SideTargetRow) error {
	switch {
	case t.Outcome.Valid || t.Decided:
		return fmt.Errorf("history: %w", ErrNotActive)
	case t.ClosingAt.Valid:
		return fmt.Errorf("history: %w", ErrFinishing)
	}
	return nil
}

func inFlight(ctx context.Context, q *sqldb.Queries, rec *SteerReceipt) error {
	reqs, err := q.OpenRequests(ctx, rec.RunID)
	if err != nil {
		return err
	}
	if len(reqs) > 0 {
		rec.InFlight = "request"
		return nil
	}
	ops, err := q.OpenOperations(ctx, rec.RunID)
	if err != nil {
		return err
	}
	if len(ops) > 0 {
		rec.InFlight, rec.OperationID, rec.Tool = "operation", ops[0].ID, ops[0].Tool
	}
	return nil
}

func steerDuplicate(ctx context.Context, q *sqldb.Queries, run, message, req string) (*SteerReceipt, error) {
	runs, err := q.WorkRunRequest(ctx, nullString(req))
	if err != nil {
		return nil, err
	}
	if len(runs) > 0 {
		return nil, fmt.Errorf("history: %w: %w", ErrRequestReused, ErrInvalid)
	}
	rows, err := q.SteeringRequest(ctx, req)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if rows[0].RunID != run || rows[0].Content != message {
		return nil, fmt.Errorf("history: %w: %w", ErrRequestReused, ErrInvalid)
	}
	st, err := q.GetSteering(ctx, rows[0].ID)
	if err != nil {
		return nil, err
	}
	return &SteerReceipt{
		Steering: Steering{
			ID: st.ID, RunID: st.RunID, Seq: int(st.Seq), State: steeringState(st.DeliveredRequestID, st.Outcome.Valid || st.Decided),
			RequestID: st.DeliveredRequestID.String, Content: message,
		},
		ConversationID: st.ConversationID, Duplicate: true,
	}, nil
}

func (p *Pending) PendingSteering(ctx context.Context) ([]Steering, error) {
	if err := p.writable(); err != nil {
		return nil, err
	}
	rows, err := p.s.q.PendingSteering(ctx, p.RunID)
	if err != nil {
		return nil, storageError("read steering", err)
	}
	return p.pending(rows), nil
}

func (p *Pending) pending(rows []sqldb.PendingSteeringRow) []Steering {
	out := make([]Steering, len(rows))
	for i, r := range rows {
		out[i] = Steering{ID: r.ID, RunID: p.RunID, Seq: int(r.Seq), State: SteeringPending, Content: r.Content, Notification: r.Notification == 1}
	}
	return out
}

func (p *Pending) CloseAcceptance(ctx context.Context) ([]Steering, error) {
	c, err := p.CloseVerdict(ctx, false)
	return c.Steering, err
}

func (s *Store) LatestRun(ctx context.Context, workspace, id string) (string, error) {
	conv, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return "", err
	}
	latest, err := s.q.LatestRun(ctx, conv)
	if err != nil {
		return "", storageError("read conversation", err)
	}
	if len(latest) == 0 {
		return "", fmt.Errorf("history: %w", ErrNoWorkHistory)
	}
	return latest[0], nil
}

func (s *Store) LiveRun(ctx context.Context, workspace, id string) (string, error) {
	conv, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return "", err
	}
	latest, err := s.q.LatestRun(ctx, conv)
	if err != nil {
		return "", storageError("read conversation", err)
	}
	if len(latest) == 0 {
		return "", nil
	}
	t, err := s.q.SideTarget(ctx, latest[0])
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", storageError("read run", err)
	case t.Outcome.Valid || t.Decided:
		return "", nil
	}
	live, err := s.live(conv)
	if err != nil || !live {
		return "", err
	}
	return latest[0], nil
}

func conversationSteering(ctx context.Context, q *sqldb.Queries, conversation string, ended map[string]bool) (map[string][]Steering, error) {
	rows, err := q.ConversationSteering(ctx, conversation)
	if err != nil {
		return nil, err
	}
	out := map[string][]Steering{}
	for _, r := range rows {
		out[r.RunID] = append(out[r.RunID], Steering{
			ID: r.ID, RunID: r.RunID, Seq: int(r.Seq), State: steeringState(r.DeliveredRequestID, ended[r.RunID]),
			RequestID: r.DeliveredRequestID.String, Content: r.Content, Notification: r.Notification == 1,
		})
	}
	return out, nil
}
