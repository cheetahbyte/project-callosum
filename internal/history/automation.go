package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"modernc.org/sqlite"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Automation runs are deterministic runs of one scheduled command (spec
// 0015): no agent, conversation, model, usage or grant. One row holds the
// run lifecycle and the automation facts. The foreground owner holds the
// run's lock file from before acceptance until Close or process exit;
// anyone else can inspect the run, and recovery decides it only once that
// lock is free. The argument vector and output are never stored.

// Automation is a validated scheduled command as acceptance stores it.
type Automation struct {
	RequestID, Workspace, Computer, User, Fingerprint string
	At, Deadline                                      time.Time
	Timeout                                           time.Duration
}

// AutomationRecord is a stored automation run.
type AutomationRecord struct {
	RunID, RequestID string
	// The request inputs an exact resend must repeat; see Matches.
	Workspace, Fingerprint string
	At, Deadline           time.Time // UTC
	Timeout                time.Duration
	// Bindings made at acceptance.
	Computer, User string
	// State is waiting, launching, stopping or the terminal outcome.
	State string
	// Outcome is the terminal run outcome (completed, incomplete, cancelled
	// or failed), or "" while unfinished.
	Outcome               string
	StartedAt, FinishedAt time.Time // FinishedAt is zero while unfinished
	IntentAt, StoppingAt  time.Time // zero when not committed
	// Settlement, set with Outcome.
	Disposition, Reason string
	Launched            bool
	ExitCode            *int
	// Live reports that an owner holds the lock of this unfinished,
	// undecided run.
	Live     bool
	Recovery *AutomationRecovery // the recorded recovery decision, or nil
}

// AutomationRecovery is the recorded decision for an automation run whose
// owner ended before settlement.
type AutomationRecovery struct {
	RunID, RequestID string
	Disposition      string // stopped if cancellation was committed, else interrupted
	Launch           string // not_started without a launch intent, else unknown
	DecidedAt        time.Time
}

// Matches reports whether a repeats the request inputs of r exactly. The
// bindings (computer, user) are not inputs: a resend reports the original
// run wherever it comes from.
func (r AutomationRecord) Matches(a Automation) bool {
	return r.RequestID == a.RequestID && r.Workspace == a.Workspace && r.Fingerprint == a.Fingerprint &&
		r.At.Equal(a.At) && r.Deadline.Equal(a.Deadline) && r.Timeout == a.Timeout
}

// AutomationRun is the journal of an accepted automation run. It holds the
// owner lock until Close. It is not safe for concurrent use.
type AutomationRun struct {
	RunID string

	s           *Store
	lock        *os.File
	fingerprint string // as accepted; rechecked when the intent commits
	intent      bool
	settled     bool
}

var (
	automationDispositions = map[string]bool{
		"missed": true, "refused": true, "not_started": true, "launch_failed": true,
		"exited": true, "timeout": true, "stopped": true, "unknown": true,
	}
	// needsIntent lists dispositions that only follow a committed intent.
	needsIntent = map[string]bool{"launch_failed": true, "exited": true, "timeout": true, "unknown": true}
	// launchedBy fixes Launched for dispositions that determine it.
	launchedBy = map[string]bool{"missed": false, "refused": false, "not_started": false, "launch_failed": false, "exited": true, "timeout": true}
	// withReason lists the dispositions that carry a reason.
	withReason = map[string]bool{"refused": true, "not_started": true}

	// errAccepted marks a request ID accepted between the check and the
	// acceptance transaction.
	errAccepted = errors.New("history: request ID was already accepted")
)

func automationLock(runID string) string { return "automations/" + runID + ".lock" }

func (a Automation) validate() error {
	inRange := func(t time.Time) bool { return !t.IsZero() && time.Unix(0, t.UnixNano()).Equal(t) }
	switch {
	case a.RequestID == "" || !isLabel(a.RequestID):
		return fmt.Errorf("history: invalid request ID: %w", ErrInvalid)
	case a.Workspace == "" || hasControl(a.Workspace) || !isLabel(a.Computer) || a.Computer == "" || !isLabel(a.User) || a.User == "":
		return fmt.Errorf("history: incomplete automation binding: %w", ErrInvalid)
	case !(Digest{SHA256: a.Fingerprint}).valid():
		return fmt.Errorf("history: invalid automation fingerprint: %w", ErrInvalid)
	case !inRange(a.At) || !inRange(a.Deadline) || !a.Deadline.After(a.At) || a.Timeout <= 0:
		return fmt.Errorf("history: invalid trigger: %w", ErrInvalid)
	}
	return nil
}

func reused() error { return fmt.Errorf("history: %w: %w", ErrRequestReused, ErrInvalid) }

// reusedTrigger is the message of the triggers of migration 0013 that
// refuse a turn or steering reusing an automation run's request ID.
const reusedTrigger = "callosum: request ID reused by an automation run"

// reusedByAutomation reports whether err is the abort of one of those
// triggers: a refusal, not a storage failure. The statement was rolled
// back and writeTx rolls back the rest.
func reusedByAutomation(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && se.Code() == sqliteConstraintTrigger && strings.Contains(se.Error(), reusedTrigger)
}

// sqliteConstraintTrigger is SQLITE_CONSTRAINT_TRIGGER, the extended code
// of RAISE(ABORT, ...).
const sqliteConstraintTrigger = 1811

// AcceptAutomation commits a new automation run and returns its journal
// holding the owner lock. For an exact resend (see Matches) it returns the
// original run's record and a nil journal, takes no lock and writes
// nothing. A request ID used for other input, by an automation run, a work
// run or steering, fails with ErrRequestReused and ErrInvalid.
func (s *Store) AcceptAutomation(ctx context.Context, a Automation) (*AutomationRun, AutomationRecord, error) {
	if err := a.validate(); err != nil {
		return nil, AutomationRecord{}, err
	}
	if err := s.poisoned(); err != nil {
		return nil, AutomationRecord{}, err
	}
	if err := ctx.Err(); err != nil {
		return nil, AutomationRecord{}, fmt.Errorf("history: %w", err)
	}
	if rec, found, err := s.ResentAutomation(ctx, a); found || err != nil {
		return nil, rec, err
	}
	r := &AutomationRun{RunID: s.newID(), s: s, fingerprint: a.Fingerprint}
	lock, err := s.automationLockTry(r.RunID)
	if err != nil {
		return nil, AutomationRecord{}, err
	}
	var row sqldb.AutomationRun
	err = s.writeTx(ctx, "accept automation", func(q *sqldb.Queries, now int64) error {
		if txErr := requestFree(ctx, q, a.RequestID); txErr != nil {
			return txErr
		}
		var txErr error
		row, txErr = q.InsertAutomation(ctx, sqldb.InsertAutomationParams{
			ID: r.RunID, ClientRequestID: a.RequestID, Workspace: a.Workspace, InstanceID: s.instance,
			Computer: a.Computer, OsUser: a.User, Fingerprint: a.Fingerprint, TriggerAt: a.At.UnixNano(),
			Deadline: a.Deadline.UnixNano(), TimeoutNs: int64(a.Timeout), Now: now,
		})
		return txErr
	})
	if err != nil {
		_ = lock.Close() // the acceptance error is the one to report
		if errors.Is(err, errAccepted) {
			// Accepted concurrently: report it as a resend would.
			rec, _, resendErr := s.ResentAutomation(ctx, a)
			return nil, rec, resendErr
		}
		return nil, AutomationRecord{}, err
	}
	r.lock = lock
	rec := automationRecord(row)
	rec.Live = true
	return r, rec, nil
}

// ResentAutomation reports the original run of an exact resend of a, with
// found true; ErrRequestReused with ErrInvalid when the request ID was used
// for other input; and found false when the ID is unused. It writes
// nothing and needs neither the trigger to be in the future nor the
// command to exist.
func (s *Store) ResentAutomation(ctx context.Context, a Automation) (AutomationRecord, bool, error) {
	rec, found, err := s.FindAutomation(ctx, a.RequestID)
	switch {
	case err != nil:
		return AutomationRecord{}, false, err
	case found && !rec.Matches(a):
		return AutomationRecord{}, true, reused()
	case found:
		return rec, true, nil
	}
	if used, err := otherRequest(ctx, s.q, a.RequestID); err != nil {
		return AutomationRecord{}, false, storageError("check request ID", err)
	} else if used {
		return AutomationRecord{}, true, reused()
	}
	return AutomationRecord{}, false, nil
}

// otherRequest reports whether a work run or steering used req.
func otherRequest(ctx context.Context, q *sqldb.Queries, req string) (bool, error) {
	runs, err := q.WorkRunRequest(ctx, nullString(req))
	if err != nil || len(runs) > 0 {
		return len(runs) > 0, err
	}
	steering, err := q.SteeringRequest(ctx, req)
	return len(steering) > 0, err
}

// requestFree refuses, inside the acceptance transaction, a request ID that
// an automation run, a work run or steering already uses.
func requestFree(ctx context.Context, q *sqldb.Queries, req string) error {
	n, err := q.AutomationRequestUsed(ctx, req)
	if err != nil {
		return err
	}
	if n > 0 {
		return refuse(errAccepted)
	}
	used, err := otherRequest(ctx, q, req)
	if err != nil {
		return err
	}
	if used {
		return refuse(reused())
	}
	return nil
}

// FindAutomation returns the automation run accepted under requestID. It
// writes nothing; it probes the owner lock.
func (s *Store) FindAutomation(ctx context.Context, requestID string) (AutomationRecord, bool, error) {
	rows, err := s.q.AutomationByRequest(ctx, requestID)
	if err != nil {
		return AutomationRecord{}, false, storageError("read automation", err)
	}
	if len(rows) == 0 {
		return AutomationRecord{}, false, nil
	}
	rec, err := s.withLiveness(rows[0])
	return rec, err == nil, err
}

// InspectAutomation returns the automation run named by a full ID or a
// unique prefix of at least four characters. It writes nothing; it probes
// the owner lock. No automation run is ErrRunNotFound; a prefix matching
// more than one run of any kind is ErrRunAmbiguous.
func (s *Store) InspectAutomation(ctx context.Context, idOrPrefix string) (AutomationRecord, error) {
	id := strings.ToLower(idOrPrefix)
	if len(id) < minPrefix || len(id) > idLen || strings.Trim(id, "0123456789abcdef") != "" {
		return AutomationRecord{}, fmt.Errorf("history: %w", ErrRunNotFound)
	}
	rows, err := s.q.FindAutomationRun(ctx, sqldb.FindAutomationRunParams{Low: id, High: id + "g"})
	if err != nil {
		return AutomationRecord{}, storageError("find run", err)
	}
	if len(rows) == 0 {
		return AutomationRecord{}, fmt.Errorf("history: %w", ErrRunNotFound)
	}
	others, err := s.q.FindRun(ctx, sqldb.FindRunParams{Low: id, High: id + "g"})
	if err != nil {
		return AutomationRecord{}, storageError("find run", err)
	}
	if len(rows)+len(others) > 1 {
		return AutomationRecord{}, fmt.Errorf("history: %w", ErrRunAmbiguous)
	}
	return s.withLiveness(rows[0])
}

// withLiveness converts row and probes its owner lock when it is unfinished
// and undecided.
func (s *Store) withLiveness(row sqldb.AutomationRun) (AutomationRecord, error) {
	rec := automationRecord(row)
	if rec.Outcome != "" || rec.Recovery != nil {
		return rec, nil
	}
	lock, err := s.automationLockTry(rec.RunID)
	if errors.Is(err, ErrConflict) {
		rec.Live = true
		return rec, nil
	}
	if err != nil {
		return AutomationRecord{}, err
	}
	if err := lock.Close(); err != nil {
		return AutomationRecord{}, fmt.Errorf("history: release automation lock: %w", ErrStorage)
	}
	return rec, nil
}

func (s *Store) automationLockTry(runID string) (*os.File, error) {
	if err := s.root.MkdirAll("automations", 0o700); err != nil {
		return nil, fsError("cannot create the data directory", err)
	}
	return lockTry(s.root, automationLock(runID))
}

func automationRecord(r sqldb.AutomationRun) AutomationRecord {
	rec := AutomationRecord{
		RunID: r.ID, RequestID: r.ClientRequestID, Workspace: r.Workspace, Fingerprint: r.Fingerprint,
		At: time.Unix(0, r.TriggerAt).UTC(), Deadline: time.Unix(0, r.Deadline).UTC(), Timeout: time.Duration(r.TimeoutNs),
		Computer: r.Computer, User: r.OsUser,
		State: r.State, Outcome: r.Outcome.String, StartedAt: time.Unix(0, r.StartedAt), FinishedAt: timeOf(r.FinishedAt),
		IntentAt: timeOf(r.IntentAt), StoppingAt: timeOf(r.StoppingAt),
		Disposition: r.Disposition.String, Reason: r.Reason.String, Launched: r.Launched.Int64 == 1,
	}
	if r.ExitCode.Valid {
		c := int(r.ExitCode.Int64)
		rec.ExitCode = &c
	}
	if r.RecoveryDisposition.Valid {
		rec.Recovery = &AutomationRecovery{
			RunID: r.ID, RequestID: r.ClientRequestID, Disposition: r.RecoveryDisposition.String,
			Launch: r.RecoveryLaunch.String, DecidedAt: timeOf(r.RecoveryDecidedAt),
		}
	}
	return rec
}

// writable reports whether r still accepts journal writes.
func (r *AutomationRun) writable() error {
	switch {
	case r.settled:
		return fmt.Errorf("history: automation run already settled: %w", ErrInvalid)
	case r.lock == nil:
		return fmt.Errorf("history: automation run already closed: %w", ErrInvalid)
	}
	return nil
}

// update runs one journal write that must change the run's row.
func (r *AutomationRun) update(ctx context.Context, op, refusal string, fn func(q *sqldb.Queries, now int64) (int64, error)) error {
	if err := r.writable(); err != nil {
		return err
	}
	return r.s.writeTx(ctx, op, func(q *sqldb.Queries, now int64) error {
		n, err := fn(q, now)
		if err == nil && n != 1 {
			err = refuse(fmt.Errorf("history: %s: %w", refusal, ErrInvalid))
		}
		return err
	})
}

// Intent commits the single launch intent. It is refused once committed,
// after an accepted cancellation, after settlement, and when the stored
// record no longer carries the fingerprint accepted.
func (r *AutomationRun) Intent(ctx context.Context) error {
	err := r.update(ctx, "record launch intent", "the run no longer accepts a launch intent", func(q *sqldb.Queries, now int64) (int64, error) {
		return q.AutomationIntent(ctx, sqldb.AutomationIntentParams{Now: nullInt(&now), ID: r.RunID, Fingerprint: r.fingerprint})
	})
	if err == nil {
		r.intent = true
	}
	return err
}

// Stopping commits an accepted cancellation: the run is stopping and keeps
// the first acceptance time. Repeating it is harmless; after settlement it
// is refused.
func (r *AutomationRun) Stopping(ctx context.Context) error {
	return r.update(ctx, "record cancellation", "the run is already decided", func(q *sqldb.Queries, now int64) (int64, error) {
		return q.AutomationStopping(ctx, sqldb.AutomationStoppingParams{Now: nullInt(&now), ID: r.RunID})
	})
}

// AutomationOutcome is the run outcome Settle records for a disposition:
// exited with code zero completes the run, stopped cancels it, unknown
// leaves it incomplete, and every other disposition fails it.
func AutomationOutcome(disposition string, exitCode *int) string {
	switch {
	case disposition == "exited" && exitCode != nil && *exitCode == 0:
		return "completed"
	case disposition == "stopped":
		return "cancelled"
	case disposition == "unknown":
		return "incomplete"
	}
	return "failed"
}

// Settle commits the settlement and the terminal run outcome (see
// AutomationOutcome) in one transaction, exactly once. A committed outcome
// or recovery decision is never rewritten.
func (r *AutomationRun) Settle(ctx context.Context, disposition, reason string, launched bool, exitCode *int) error {
	invalid := func(what string) error {
		return fmt.Errorf("history: invalid settlement: %s: %w", what, ErrInvalid)
	}
	fixed, determined := launchedBy[disposition]
	switch {
	case !automationDispositions[disposition]:
		return invalid("unknown disposition")
	case !isLabel(reason), withReason[disposition] != (reason != ""):
		return invalid("reason")
	case (disposition == "exited") != (exitCode != nil):
		return invalid("an exit code is required exactly for exited")
	case determined && launched != fixed:
		return invalid("launched does not match the disposition")
	case (launched || needsIntent[disposition]) && !r.intent:
		return invalid("no launch intent was committed")
	}
	var code *int64
	if exitCode != nil {
		c := int64(*exitCode)
		code = &c
	}
	outcome := AutomationOutcome(disposition, exitCode)
	err := r.update(ctx, "record automation outcome", "the run is already decided", func(q *sqldb.Queries, now int64) (int64, error) {
		return q.SettleAutomation(ctx, sqldb.SettleAutomationParams{
			Disposition: nullString(disposition), Reason: nullString(reason),
			Launched: sql.NullInt64{Int64: boolInt(launched), Valid: true}, ExitCode: nullInt(code),
			Outcome: nullString(outcome), Now: nullInt(&now), ID: r.RunID,
		})
	})
	if err == nil {
		r.settled = true
	}
	return err
}

// Close releases the owner lock. It is safe to call more than once.
func (r *AutomationRun) Close() error {
	if r.lock == nil {
		return nil
	}
	err := r.lock.Close()
	r.lock = nil
	if err != nil {
		return fmt.Errorf("history: release automation lock: %w", ErrStorage)
	}
	return nil
}

// RecoverAutomations records a recovery decision for every unfinished,
// undecided automation run whose owner lock is free. A run whose lock is
// held is live and left untouched. It never launches, kills or settles.
func (s *Store) RecoverAutomations(ctx context.Context) ([]AutomationRecovery, error) {
	if err := s.poisoned(); err != nil {
		return nil, err
	}
	ids, err := s.q.UndecidedAutomations(ctx)
	if err != nil {
		return nil, storageError("find automation runs to recover", err)
	}
	var out []AutomationRecovery
	for _, id := range ids {
		rec, decided, err := s.recoverAutomation(ctx, id)
		if err != nil {
			return out, err
		}
		if decided {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (s *Store) recoverAutomation(ctx context.Context, id string) (AutomationRecovery, bool, error) {
	lock, err := s.automationLockTry(id)
	if errors.Is(err, ErrConflict) {
		return AutomationRecovery{}, false, nil // a live owner holds it
	}
	if err != nil {
		return AutomationRecovery{}, false, err
	}
	defer func() { _ = lock.Close() }() // releasing the lock cannot lose data
	var rows []sqldb.AutomationRun
	err = s.writeTx(ctx, "record automation recovery", func(q *sqldb.Queries, now int64) error {
		var txErr error
		rows, txErr = q.RecoverAutomation(ctx, sqldb.RecoverAutomationParams{Now: nullInt(&now), InstanceID: nullString(s.instance), ID: id})
		return txErr
	})
	if err != nil || len(rows) == 0 {
		return AutomationRecovery{}, false, err
	}
	return *automationRecord(rows[0]).Recovery, true, nil
}
