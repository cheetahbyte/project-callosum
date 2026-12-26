package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Reconstruction and recovery derive call states from stored facts and
// never modify a row while reading. A recovery is a recorded decision that
// adds one row; run outcomes and operations are never rewritten.

// supportedFormat is the newest run record format this package reads.
const supportedFormat = 1

// Call states derived from stored facts.
const (
	CallConfirmed  = "confirmed"   // settled, with an effect other than unknown
	CallUnknown    = "unknown"     // an intent without a settlement, or a settled unknown effect
	CallNotStarted = "not_started" // a reply call without an intent, or cancelled before dispatch
	CallRefused    = "refused"     // rejected, or denied in a legacy run
)

// Reply is a committed model reply.
type Reply struct {
	RequestID string
	Text      string // retained runs only
	Aborted   bool
	Calls     []Call // in position order; empty for an aborted reply
}

// Call is one call of a committed reply with its derived state. The
// operation fields come from the operation paired with it, if any.
type Call struct {
	Position    int
	CallID      string
	Tool        string          // operational label: offered tool or "unknown"
	Name        string          // retained runs only: the name the model sent
	Arguments   json.RawMessage // retained runs only
	State       string          // CallConfirmed, CallUnknown, CallNotStarted or CallRefused
	OperationID string          // the first operation paired within this reply, if any

	Outcome, Effect, Path, ShellStatus string
	ExitCode                           *int
	Result                             *Result // retained runs only, when settled and paired
	// MaskedBy is the model request that first sent this call's result
	// masked, or blank. A masked result is sent masked from then on; Result
	// still holds the unchanged original.
	MaskedBy string
}

// Recovery is the recorded decision for a run that ended without a terminal
// outcome. Calls lists its unknown and not-started calls in order.
type Recovery struct {
	RunID, ConversationID, Disposition string // Disposition is interrupted or stopped
	Calls                              []Call
	Confirmed, Unknown, NotStarted     int
}

func newerFormat(runID string, format int64) *RunError {
	return &RunError{RunID: runID, Reason: fmt.Sprintf("record format %d is newer than this callosum supports; upgrade callosum", format)}
}

func corrupt(runID, reason string) *RunError {
	return &RunError{RunID: runID, Reason: "record cannot be decoded: " + reason}
}

// turns reconstructs the executions of a conversation in order. A run that
// fails closed returns its *RunError.
func turns(ctx context.Context, q *sqldb.Queries, conversation string) ([]Turn, error) {
	rows, err := q.ListTurns(ctx, conversation)
	if err != nil {
		return nil, storageError("read conversation", err)
	}
	out := make([]Turn, len(rows))
	ended := map[string]bool{}
	for _, r := range rows {
		ended[r.ID] = r.Outcome.Valid || r.Disposition.Valid
	}
	steering, err := conversationSteering(ctx, q, conversation, ended)
	if err != nil {
		return nil, storageError("read steering", err)
	}
	notices, err := conversationNotices(ctx, q, conversation, steering, ended)
	if err != nil {
		return nil, storageError("read notices", err)
	}
	files, err := conversationAttachments(ctx, q, conversation)
	if err != nil {
		return nil, err
	}
	for i, r := range rows {
		t := Turn{
			RunID: r.ID, Prompt: r.Prompt, Answer: r.Answer.String, Outcome: turnOutcome(r.Outcome, r.Disposition),
			Snapshot: r.Snapshot.String, Attachments: files[r.ID], Steering: steering[r.ID], Notices: notices[r.ID],
		}
		if r.WorkRunID.Valid {
			if r.Format.Int64 > supportedFormat {
				return nil, newerFormat(r.ID, r.Format.Int64)
			}
			t.Retained = r.RetainContext.Int64 == 1
			if t.Replies, err = loadReplies(ctx, q, r.ID, t.Retained); err != nil {
				return nil, err
			}
		}
		out[i] = t
	}
	return out, nil
}

// loadReplies derives the committed replies of a run and their calls.
// Pairing within a reply: each call takes, among the not yet paired
// operations of its request with its call ID, the one with the lowest
// sequence. Later duplicates and operations that match no call are ignored.
func loadReplies(ctx context.Context, q *sqldb.Queries, runID string, retained bool) ([]Reply, error) {
	f, err := readFacts(ctx, q, runID, retained)
	if err != nil {
		return nil, storageError("read work history", err)
	}
	for id := range f.results {
		if o, ok := f.ops[id]; !ok || !o.SettledAt.Valid {
			return nil, corrupt(runID, "a retained result belongs to no settled operation")
		}
	}
	var out []Reply
	for _, r := range f.requests {
		ops := f.byRequest[r.ID]
		switch {
		case r.Aborted.Valid:
			reply, err := f.reply(runID, r, ops, retained)
			if err != nil {
				return nil, err
			}
			out = append(out, reply)
		case len(ops) == 0:
		case retained:
			return nil, corrupt(runID, "operations without a committed reply")
		default:
			// Recorded before replies were: the first operation of each call
			// ID stands for its call.
			out = append(out, legacyReply(r.ID, ops, f))
		}
	}
	if retained && len(out) != len(f.replies) {
		return nil, corrupt(runID, "a retained reply belongs to no committed reply")
	}
	return out, nil
}

// reply derives a committed reply and pairs its calls with ops, the
// operations of its request in sequence order.
func (f *facts) reply(runID string, r sqldb.ModelRequest, ops []sqldb.Operation, retained bool) (Reply, error) {
	reply := Reply{RequestID: r.ID, Aborted: r.Aborted.Int64 == 1}
	calls := f.calls[r.ID]
	if reply.Aborted && len(calls) > 0 {
		return Reply{}, corrupt(runID, "an aborted reply has calls")
	}
	var sent map[int64]storedCall
	if retained {
		cr, ok := f.replies[r.ID]
		if !ok {
			return Reply{}, corrupt(runID, "a retained reply is missing")
		}
		var err error
		if sent, err = decodeCalls(cr, reply.Aborted, calls); err != nil {
			return Reply{}, corrupt(runID, err.Error())
		}
		reply.Text = cr.Text
	}
	paired := map[string]bool{}
	for _, c := range calls {
		call := Call{Position: int(c.Position), CallID: c.CallID, Tool: c.Tool, State: CallNotStarted}
		if sc, ok := sent[c.Position]; ok {
			call.Name = sc.Name
			if sc.Arguments != "" {
				call.Arguments = json.RawMessage(sc.Arguments)
			}
		}
		for _, o := range ops {
			if o.CallID == c.CallID && !paired[o.ID] {
				paired[o.ID] = true
				f.fill(&call, o)
				break
			}
		}
		reply.Calls = append(reply.Calls, call)
	}
	return reply, nil
}

func decodeCalls(cr sqldb.ContextReply, aborted bool, calls []sqldb.ReplyCall) (map[int64]storedCall, error) {
	if (cr.Aborted == 1) != aborted {
		return nil, errors.New("a retained reply does not match its request")
	}
	var stored []storedCall
	if err := json.Unmarshal([]byte(cr.Calls), &stored); err != nil {
		return nil, errors.New("a retained reply is not valid")
	}
	sent := make(map[int64]storedCall, len(stored))
	for _, sc := range stored {
		sent[sc.Position] = sc
	}
	if len(sent) != len(stored) || len(stored) != len(calls) {
		return nil, errors.New("a retained reply does not match its calls")
	}
	for _, c := range calls {
		if _, ok := sent[c.Position]; !ok {
			return nil, errors.New("a retained reply does not match its calls")
		}
	}
	return sent, nil
}

func legacyReply(requestID string, ops []sqldb.Operation, f *facts) Reply {
	reply := Reply{RequestID: requestID}
	seen := map[string]bool{}
	for i, o := range ops {
		if seen[o.CallID] {
			continue
		}
		seen[o.CallID] = true
		call := Call{Position: i, CallID: o.CallID, Tool: o.Tool}
		if o.Position.Valid {
			call.Position = int(o.Position.Int64)
		}
		f.fill(&call, o)
		reply.Calls = append(reply.Calls, call)
	}
	return reply
}

// facts are the stored records of one run.
type facts struct {
	requests  []sqldb.ModelRequest
	byRequest map[string][]sqldb.Operation // in sequence order
	ops       map[string]sqldb.Operation
	paths     map[string]string
	calls     map[string][]sqldb.ReplyCall // in position order
	replies   map[string]sqldb.ContextReply
	results   map[string]sqldb.ContextResult
	masks     map[string]string // masking request by operation
}

func readFacts(ctx context.Context, q *sqldb.Queries, runID string, retained bool) (*facts, error) {
	f := &facts{
		byRequest: map[string][]sqldb.Operation{}, ops: map[string]sqldb.Operation{}, paths: map[string]string{},
		calls: map[string][]sqldb.ReplyCall{}, replies: map[string]sqldb.ContextReply{}, results: map[string]sqldb.ContextResult{},
		masks: map[string]string{},
	}
	var err error
	if f.requests, err = q.ListRequests(ctx, runID); err != nil {
		return nil, err
	}
	ops, err := q.ListOperations(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, o := range ops {
		f.ops[o.ID] = o
		if o.ParentID.Valid {
			continue // a call a code script made stands for no call of a reply
		}
		f.byRequest[o.RequestID] = append(f.byRequest[o.RequestID], o)
	}
	changes, err := q.ListChanges(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		f.paths[c.OperationID] = c.Path
	}
	calls, err := q.ListReplyCalls(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, c := range calls {
		f.calls[c.RequestID] = append(f.calls[c.RequestID], c)
	}
	masks, err := q.ListContextMasks(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, m := range masks {
		f.masks[m.OperationID] = m.RequestID
	}
	if !retained {
		return f, nil
	}
	replies, err := q.ListContextReplies(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, r := range replies {
		f.replies[r.RequestID] = r
	}
	results, err := q.ListContextResults(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, r := range results {
		f.results[r.OperationID] = r
	}
	return f, nil
}

// fill sets the call's state and operation fields from its paired operation.
func (f *facts) fill(c *Call, o sqldb.Operation) {
	rec := operationRecord(o, false)
	c.OperationID, c.Outcome, c.Effect, c.ShellStatus, c.ExitCode = o.ID, rec.Outcome, rec.Effect, rec.ShellStatus, rec.ExitCode
	c.Path = f.paths[o.ID]
	c.MaskedBy = f.masks[o.ID]
	switch {
	case o.Decision != "allowed":
		c.State = CallRefused
	case !o.SettledAt.Valid:
		c.State = CallUnknown
	case o.Outcome.String == "cancelled" && o.Effect.String == "none":
		c.State = CallNotStarted
	case o.Effect.String == "unknown":
		c.State = CallUnknown
	default:
		c.State = CallConfirmed
	}
	if r, ok := f.results[o.ID]; ok {
		c.Result = &Result{Content: r.Content, IsError: r.IsError == 1}
	}
}

// summarize builds a recovery from derived replies.
func summarize(runID, conversation, disposition string, replies []Reply) Recovery {
	rec := Recovery{RunID: runID, ConversationID: conversation, Disposition: disposition}
	for _, reply := range replies {
		for _, c := range reply.Calls {
			switch c.State {
			case CallConfirmed:
				rec.Confirmed++
			case CallUnknown:
				rec.Unknown++
				rec.Calls = append(rec.Calls, c)
			case CallNotStarted:
				rec.NotStarted++
				rec.Calls = append(rec.Calls, c)
			}
		}
	}
	return rec
}

// storedRecovery returns the recorded decision of a run, or nil.
func storedRecovery(ctx context.Context, q *sqldb.Queries, runID, conversation string, replies []Reply) (*Recovery, error) {
	rows, err := q.GetRecovery(ctx, runID)
	if err != nil {
		return nil, storageError("read recovery", err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	r := rows[0]
	rec := summarize(runID, conversation, r.Disposition, replies)
	rec.Confirmed, rec.Unknown, rec.NotStarted = int(r.Confirmed), int(r.Unknown), int(r.NotStarted)
	return &rec, nil
}

// recoverRun records the recovery decision of a dead run in q's
// transaction if the run is still unfinished and undecided, with the
// notice for its parent when it was delegated. The caller holds the run's
// conversation lock. A run that fails closed returns its *RunError.
func (s *Store) recoverRun(ctx context.Context, q *sqldb.Queries, runID string, now int64) (Recovery, bool, error) {
	w, err := q.GetWorkRun(ctx, runID)
	if err != nil {
		return Recovery{}, false, err
	}
	if w.Format > supportedFormat {
		return Recovery{}, false, newerFormat(runID, w.Format)
	}
	replies, err := loadReplies(ctx, q, runID, w.RetainContext == 1)
	if err != nil {
		return Recovery{}, false, err
	}
	existing, err := storedRecovery(ctx, q, runID, w.ConversationID, replies)
	if err != nil || existing != nil || w.Outcome.Valid {
		return Recovery{}, false, err
	}
	disposition := "interrupted"
	if w.CancelAcceptedAt.Valid {
		disposition = "stopped"
	}
	rec := summarize(runID, w.ConversationID, disposition, replies)
	err = q.InsertRecovery(ctx, sqldb.InsertRecoveryParams{
		RunID: runID, Disposition: disposition, Confirmed: int64(rec.Confirmed), Unknown: int64(rec.Unknown),
		NotStarted: int64(rec.NotStarted), InstanceID: s.instance, DecidedAt: now,
	})
	if err == nil { // a no-op for a run that was not delegated
		err = q.InsertNotice(ctx, sqldb.InsertNoticeParams{Outcome: disposition, Summary: recoverySummary(rec), Now: now, ChildRunID: runID})
	}
	return rec, err == nil, err
}

// Recover records a recovery decision for every unfinished, undecided run
// in the store whose owner is gone: its conversation lock is free. A run
// whose lock is held is live and left untouched. A run that fails closed is
// reported in the second result and the sweep continues. Recover only
// reports; it never resumes anything.
func (s *Store) Recover(ctx context.Context) ([]Recovery, []RunError, error) {
	if err := s.poisoned(); err != nil {
		return nil, nil, err
	}
	runs, err := s.q.UndecidedRuns(ctx)
	if err != nil {
		return nil, nil, storageError("find runs to recover", err)
	}
	var recovered []Recovery
	var failed []RunError
	for i := 0; i < len(runs); {
		conv := runs[i].ConversationID
		j := i
		for j < len(runs) && runs[j].ConversationID == conv {
			j++
		}
		recs, fails, err := s.recoverConversation(ctx, conv, runs[i:j])
		recovered, failed = append(recovered, recs...), append(failed, fails...)
		if err != nil {
			return recovered, failed, err
		}
		i = j
	}
	return recovered, failed, nil
}

func (s *Store) recoverConversation(ctx context.Context, conv string, runs []sqldb.UndecidedRunsRow) ([]Recovery, []RunError, error) {
	lock, err := lockTry(s.root, "turns/"+conv+".lock")
	if errors.Is(err, ErrConflict) {
		return nil, nil, nil // a live owner holds it
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = lock.Close() }() // releasing the lock cannot lose data
	var recovered []Recovery
	var failed []RunError
	for _, r := range runs {
		var rec Recovery
		var decided bool
		err := s.writeTx(ctx, "record recovery", func(q *sqldb.Queries, now int64) error {
			var err error
			rec, decided, err = s.recoverRun(ctx, q, r.ID, now)
			return refuseRunError(err)
		})
		var re *RunError
		switch {
		case errors.As(err, &re):
			failed = append(failed, *re)
		case err != nil:
			return recovered, failed, err
		case decided:
			recovered = append(recovered, rec)
		}
	}
	return recovered, failed, nil
}

// live reports whether another holder has the conversation lock. It takes
// and immediately releases the lock when it is free.
func (s *Store) live(conv string) (bool, error) {
	lock, err := lockProbe(s.root, "turns/"+conv+".lock")
	if errors.Is(err, ErrConflict) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if err := lock.Close(); err != nil {
		return false, fmt.Errorf("history: release conversation lock: %w", ErrStorage)
	}
	return false, nil
}
