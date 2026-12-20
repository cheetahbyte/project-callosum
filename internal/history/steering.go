package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Steering is an explicit correction of a live run, recorded in the
// transcript side. The run reads pending steering before every model
// request and delivers it in that request; recording the request marks it
// delivered in the same transaction. An operation intent is refused while
// steering is pending, and a final reply closes acceptance only when none
// is pending, so a reply based on the old objective never completes the
// revised work. Every check and change is one immediate transaction, which
// serializes acceptance against delivery, tool intent and completion.

// MaxSteeringBytes is the longest steering message.
const MaxSteeringBytes = 16384

// Steering states.
const (
	SteeringPending     = "pending"     // accepted, not yet sent
	SteeringDelivered   = "delivered"   // sent in a model request
	SteeringUndelivered = "undelivered" // the run ended without sending it
)

// Side run kinds.
const (
	SideQuestion = "question"  // ask: only the question as context
	SideFollowUp = "follow_up" // resume during live work: a snapshot, then the message
)

// Errors of steering.
var (
	// ErrSteered refuses an operation intent while steering is pending for
	// the run. Nothing was recorded; the call must not start.
	ErrSteered = errors.New("steering is pending for this run; the call was not started")
	// ErrFinishing refuses steering for a run whose final reply closed
	// acceptance.
	ErrFinishing = errors.New("the run is finishing: its final reply was accepted, so it takes no more steering")
)

// Steering is one steering message of a run.
type Steering struct {
	ID, RunID string
	Seq       int
	State     string // SteeringPending, SteeringDelivered or SteeringUndelivered
	RequestID string // the delivering request, or ""
	Content   string // empty where only metadata is read (Inspect)
}

// SteerReceipt reports accepted steering, or the original steering of a
// resent request.
type SteerReceipt struct {
	Steering
	ConversationID string
	// Duplicate is true when the request was already accepted: nothing new
	// was recorded and State is the current state.
	Duplicate bool
	// InFlight is what the run was doing at acceptance: "request" (a model
	// request is outstanding), "operation" (OperationID with Tool is
	// running) or "none". Empty for a duplicate.
	InFlight          string
	OperationID, Tool string
}

// steeringState derives a state from the delivery and whether the run has
// ended: a terminal outcome or a recovery decision.
func steeringState(delivered sql.NullString, ended bool) string {
	switch {
	case delivered.Valid:
		return SteeringDelivered
	case ended:
		return SteeringUndelivered
	}
	return SteeringPending
}

// Steer records message as steering for runID (or a unique prefix) in
// workspace under the client request requestID. The run must be live: no
// outcome, no recovery decision, acceptance not closed, and its owner lock
// held (probed without waiting just before the transaction). A resent
// request for the same run and message reports the original steering.
func (s *Store) Steer(ctx context.Context, workspace, runID, message, requestID string) (SteerReceipt, error) {
	switch {
	case workspace == "":
		return SteerReceipt{}, fmt.Errorf("history: no workspace: %w", ErrInvalid)
	case strings.TrimSpace(message) == "" || len(message) > MaxSteeringBytes || !utf8.ValidString(message):
		return SteerReceipt{}, fmt.Errorf("history: a steering message must be non-empty text of at most %d bytes: %w", MaxSteeringBytes, ErrInvalid)
	case requestID == "" || !isLabel(requestID):
		return SteerReceipt{}, fmt.Errorf("history: invalid request ID: %w", ErrInvalid)
	}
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
			Steering:       Steering{ID: randomID(), RunID: id, Seq: int(seq), State: SteeringPending, Content: message},
			ConversationID: t.ConversationID, InFlight: "none",
		}
		if insertErr := q.InsertSteering(ctx, sqldb.InsertSteeringParams{
			ID: rec.ID, RunID: id, Seq: seq, Content: message, ClientRequestID: requestID, AcceptedAt: now,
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

// steerTarget checks, outside a transaction, that run takes steering from
// workspace and that its owner lock is held.
func (s *Store) steerTarget(ctx context.Context, workspace, run string) error {
	t, err := s.q.SideTarget(ctx, run)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return fmt.Errorf("history: %w", ErrNoWorkHistory)
	case err != nil:
		return storageError("read run", err)
	case t.Workspace != workspace:
		return fmt.Errorf("history: %w", ErrRunWorkspace)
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

// steerable checks that a run takes steering, apart from its owner lock.
func steerable(t sqldb.SideTargetRow) error {
	switch {
	case t.Outcome.Valid || t.Decided:
		return fmt.Errorf("history: %w", ErrNotActive)
	case t.ClosingAt.Valid:
		return fmt.Errorf("history: %w", ErrFinishing)
	}
	return nil
}

// inFlight records in rec what the run is doing: an outstanding model
// request, else a running operation, else nothing.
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

// steerDuplicate returns the original steering when req was already
// accepted as steering of run with message, and ErrInvalid when req was
// used for anything else. Request IDs are unique across runs and steering.
func steerDuplicate(ctx context.Context, q *sqldb.Queries, run, message, req string) (*SteerReceipt, error) {
	runs, err := q.WorkRunRequest(ctx, nullString(req))
	if err != nil {
		return nil, err
	}
	if len(runs) > 0 {
		return nil, fmt.Errorf("history: request ID was already used for other input: %w", ErrInvalid)
	}
	rows, err := q.SteeringRequest(ctx, req)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if rows[0].RunID != run || rows[0].Content != message {
		return nil, fmt.Errorf("history: request ID was already used for other input: %w", ErrInvalid)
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

// PendingSteering returns the run's pending steering in acceptance order.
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
		out[i] = Steering{ID: r.ID, RunID: p.RunID, Seq: int(r.Seq), State: SteeringPending, Content: r.Content}
	}
	return out
}

// CloseAcceptance is called when a final reply would complete the run. In
// one transaction it returns the pending steering, if any, without
// changing it; otherwise it closes acceptance, after which Steer refuses
// the run. Finish is still required.
func (p *Pending) CloseAcceptance(ctx context.Context) ([]Steering, error) {
	var pending []Steering
	err := p.write(ctx, "close acceptance", func(q *sqldb.Queries, now int64) error {
		rows, err := q.PendingSteering(ctx, p.RunID)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			pending = p.pending(rows)
			return nil
		}
		return q.CloseAcceptance(ctx, sqldb.CloseAcceptanceParams{Now: nullInt(&now), RunID: p.RunID})
	})
	return pending, err
}

// LiveRun returns the latest run of conversation id (or a unique prefix)
// in workspace when it is live: unfinished, undecided and with its owner
// holding the conversation lock (probed without waiting). Otherwise it
// returns "".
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
		return "", nil // recorded before work history: never live now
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

// conversationSteering returns the steering of a conversation's runs by
// run ID, in order, with states derived from the runs' outcomes.
func conversationSteering(ctx context.Context, q *sqldb.Queries, conversation string, ended map[string]bool) (map[string][]Steering, error) {
	rows, err := q.ConversationSteering(ctx, conversation)
	if err != nil {
		return nil, err
	}
	out := map[string][]Steering{}
	for _, r := range rows {
		out[r.RunID] = append(out[r.RunID], Steering{
			ID: r.ID, RunID: r.RunID, Seq: int(r.Seq), State: steeringState(r.DeliveredRequestID, ended[r.RunID]),
			RequestID: r.DeliveredRequestID.String, Content: r.Content,
		})
	}
	return out, nil
}
