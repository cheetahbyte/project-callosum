package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

// Errors about workspace cleanup (spec 0091).
var (
	ErrCheckoutNotManaged = errors.New("no managed checkout at that path")
	ErrRetirementNotFound = errors.New("no checkout retirement with that ID")
	// ErrCleanupChanged refuses a step decided from facts that no longer hold.
	ErrCleanupChanged = errors.New("the checkout, its cleanup policy or its work changed")
	// ErrWorkspaceRetired refuses new work in a workspace being retired or retired.
	ErrWorkspaceRetired = errors.New("this workspace was retired; its files are preserved and can be restored")
)

// Retirement states. The first three block new work in the workspace.
const (
	RetirementRetiring  = "retiring"
	RetirementRetired   = "retired"
	RetirementPartial   = "partial"
	RetirementAbandoned = "abandoned"
	RetirementRestored  = "restored"
)

// ManagedCheckout is a checkout the runtime created. Repository is the
// absolute common Git directory and Creation opaque JSON about its origin.
type ManagedCheckout struct {
	ID, Path, Repository, Branch, Base, Creation string
	CreatedAt                                    time.Time
	Kept                                         bool
	EligibleSince                                time.Time
	EligibleKey                                  string
	CheckedAt                                    time.Time
	Reason                                       string
}

// CleanupPolicy is the cleanup choice of one repository. Revision changes
// with every changed choice.
type CleanupPolicy struct {
	Repository           string
	Enabled              bool
	Target               string
	Grace                time.Duration
	DeleteBranch, GitHub bool
	GitHubRepository     string
	Revision             int64
	UpdatedAt            time.Time
}

// CheckoutRetirement is one attempt to retire a checkout, with its steps in order.
type CheckoutRetirement struct {
	ID, CheckoutID, Repository, Path, Recovery, Branch, Tip, Target, TargetCommit, Evidence, Proof, State string
	DeleteBranch                                                                                          bool
	StartedAt, UpdatedAt                                                                                  time.Time
	Steps                                                                                                 []RetirementStep
}

// RetirementStep is one observed step of a retirement.
type RetirementStep struct {
	Name, Outcome, Detail string
	At                    time.Time
}

const selectCheckout = `
SELECT c.id, c.path, c.repository, c.branch, c.base, c.creation, c.created_at,
       c.kept, c.eligible_since, c.eligible_key, c.checked_at, c.reason
FROM managed_checkouts c `

const listCheckouts = selectCheckout + `
WHERE (?1 = '' OR c.repository = ?1)
  AND NOT EXISTS (SELECT 1 FROM checkout_retirements r WHERE r.checkout_id = c.id AND r.state IN ('retired', 'partial'))
ORDER BY c.seq`

const keepCheckout = `
UPDATE managed_checkouts SET kept = ?, eligible_since = NULL, eligible_key = ''
WHERE repository = ? AND path = ?
  AND NOT EXISTS (SELECT 1 FROM checkout_retirements r WHERE r.checkout_id = managed_checkouts.id AND r.state IN ('retired', 'partial'))`

const selectPolicy = `
SELECT repository, enabled, target, grace_ns, delete_branch, github, github_repository, revision, updated_at
FROM cleanup_policies `

const savePolicy = `
INSERT INTO cleanup_policies (repository, enabled, target, grace_ns, delete_branch, github, github_repository, revision, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (repository) DO UPDATE SET enabled = excluded.enabled, target = excluded.target, grace_ns = excluded.grace_ns,
    delete_branch = excluded.delete_branch, github = excluded.github, github_repository = excluded.github_repository,
    revision = excluded.revision, updated_at = excluded.updated_at`

const retirableCheckout = `
SELECT c.path, c.repository FROM managed_checkouts c
JOIN cleanup_policies p ON p.repository = c.repository
WHERE c.id = ?1 AND p.enabled = 1 AND p.revision = ?2
  AND c.kept = 0 AND c.eligible_since IS NOT NULL AND c.eligible_key = ?3
  AND NOT EXISTS (SELECT 1 FROM checkout_retirements r
                  WHERE r.id = ?4 OR (r.checkout_id = c.id AND r.state IN ('retiring', 'retired', 'partial')))`

const insertRetirement = `
INSERT INTO checkout_retirements (id, checkout_id, repository, path, recovery, branch, tip, target, target_commit,
                                  evidence, proof, state, delete_branch, started_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`

const insertRetirementStep = `
INSERT INTO checkout_retirement_steps (retirement_id, seq, name, outcome, detail, at)
SELECT ?1, count(*) + 1, ?2, ?3, ?4, ?5 FROM checkout_retirement_steps WHERE retirement_id = ?1`

const listRetirements = `
SELECT r.id, r.checkout_id, r.repository, r.path, r.recovery, r.branch, r.tip, r.target, r.target_commit,
       r.evidence, r.proof, r.state, r.delete_branch, r.started_at, r.updated_at,
       coalesce(s.name, ''), coalesce(s.outcome, ''), coalesce(s.detail, ''), s.at
FROM checkout_retirements r
LEFT JOIN checkout_retirement_steps s ON s.retirement_id = r.id
WHERE (?1 = '' OR r.repository = ?1) AND (?2 = '' OR r.id = ?2) AND (?3 = '' OR r.path = ?3 OR substr(?3, 1, length(r.path) + 1) = r.path || '/')
ORDER BY r.seq DESC, s.seq`

// Work below a checkout counts as its own: '0' is the character after '/'.
const pendingWork = `
SELECT 'a run has not finished' WHERE EXISTS (
    SELECT 1 FROM conversations c
    JOIN runs r ON r.conversation_id = c.id
    LEFT JOIN recoveries rec ON rec.run_id = r.id
    WHERE (c.workspace = ?1 OR c.workspace >= ?1 || '/' AND c.workspace < ?1 || '0') AND r.outcome IS NULL AND rec.run_id IS NULL)
UNION ALL
SELECT 'a queued message has not started' WHERE EXISTS (
    SELECT 1 FROM queued_messages q
    JOIN conversations c ON c.id = q.conversation_id
    WHERE (c.workspace = ?1 OR c.workspace >= ?1 || '/' AND c.workspace < ?1 || '0') AND q.state = 'queued')
UNION ALL
SELECT 'a job has no recorded ending' WHERE EXISTS (
    SELECT 1 FROM jobs WHERE (workspace = ?1 OR workspace >= ?1 || '/' AND workspace < ?1 || '0') AND state IN ('accepted', 'running'))
UNION ALL
SELECT 'an automation run has not finished' WHERE EXISTS (
    SELECT 1 FROM automation_runs WHERE (workspace = ?1 OR workspace >= ?1 || '/' AND workspace < ?1 || '0') AND outcome IS NULL AND recovery_disposition IS NULL)
UNION ALL
SELECT 'an assistant responsibility repeats here' WHERE EXISTS (
    SELECT 1 FROM assistant_responsibilities resp
    JOIN assistant_repeats rep ON rep.responsibility_id = resp.id
    WHERE (resp.workspace = ?1 OR resp.workspace >= ?1 || '/' AND resp.workspace < ?1 || '0') AND resp.ended_at IS NULL)
UNION ALL
SELECT 'triggered assistant work has not started' WHERE EXISTS (
    SELECT 1 FROM assistant_responsibilities resp
    JOIN assistant_work w ON w.responsibility_id = resp.id
    WHERE (resp.workspace = ?1 OR resp.workspace >= ?1 || '/' AND resp.workspace < ?1 || '0') AND resp.ended_at IS NULL AND w.run_id IS NULL AND w.recurring = 0
      AND NOT EXISTS (
          SELECT 1 FROM assistant_event_deliveries d
          WHERE d.trigger_id = w.id AND NOT EXISTS (SELECT 1 FROM assistant_event_rules rule WHERE rule.id = d.rule_id)))
UNION ALL
SELECT 'a matched event has not started its work' WHERE EXISTS (
    SELECT 1 FROM assistant_events e
    JOIN assistant_event_deliveries d ON d.event_id = e.id
    JOIN assistant_event_rules rule ON rule.id = d.rule_id
    JOIN assistant_responsibilities resp ON resp.id = d.responsibility_id
    WHERE (e.workspace = ?1 OR e.workspace >= ?1 || '/' AND e.workspace < ?1 || '0') AND d.disposition = 'matched' AND resp.ended_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM assistant_work w WHERE w.id = d.trigger_id AND w.run_id IS NOT NULL))
UNION ALL
SELECT 'requested project work has not started' WHERE EXISTS (
    SELECT 1 FROM project_work w
    JOIN project_agent_runs a ON a.work_id = w.id
    WHERE (w.workspace = ?1 OR w.workspace >= ?1 || '/' AND w.workspace < ?1 || '0') AND a.run_id IS NULL
      AND NOT EXISTS (SELECT 1 FROM work_runs run WHERE run.client_request_id = a.request_id))
UNION ALL
SELECT 'work requested in an assistant chat has not started' WHERE EXISTS (
    SELECT 1 FROM assistant_chat_work chat
    WHERE (chat.workspace = ?1 OR chat.workspace >= ?1 || '/' AND chat.workspace < ?1 || '0') AND NOT EXISTS (SELECT 1 FROM project_work w WHERE w.id = chat.work_id))
LIMIT 1`

// None of these rows is ever deleted, so each count only grows.
const workspaceRevision = `
SELECT (SELECT count(*) || '.' || count(r.outcome) || '.' || count(rec.run_id)
        FROM conversations c
        JOIN runs r ON r.conversation_id = c.id
        LEFT JOIN recoveries rec ON rec.run_id = r.id
        WHERE (c.workspace = ?1 OR c.workspace >= ?1 || '/' AND c.workspace < ?1 || '0'))
    || '.' ||
       (SELECT count(*) || '.' || count(CASE WHEN state NOT IN ('accepted', 'running') THEN 1 END)
        FROM jobs WHERE (workspace = ?1 OR workspace >= ?1 || '/' AND workspace < ?1 || '0'))
    || '.' ||
       (SELECT count(*) || '.' || count(outcome) || '.' || count(recovery_disposition)
        FROM automation_runs WHERE (workspace = ?1 OR workspace >= ?1 || '/' AND workspace < ?1 || '0'))`

type rowScanner interface{ Scan(dest ...any) error }

type rowQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// cleanupTx runs fn in one write transaction. Unlike work history, a failed
// write does not fail the store: a sweep can be repeated.
func (s *Store) cleanupTx(ctx context.Context, op string, fn func(tx *sql.Tx, now time.Time) error) error {
	if err := s.poisoned(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storageError(op, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx, s.now()); err != nil {
		if r, ok := errors.AsType[*refusal](err); ok {
			return fmt.Errorf("history: %w", r.err)
		}
		return storageError(op, err)
	}
	if err := tx.Commit(); err != nil {
		return storageError(op, err)
	}
	return nil
}

// RecordManagedCheckout records a checkout the runtime created, once per path.
func (s *Store) RecordManagedCheckout(ctx context.Context, c ManagedCheckout) (ManagedCheckout, error) {
	if c.Path == "" || c.Repository == "" {
		return ManagedCheckout{}, fmt.Errorf("history: incomplete checkout: %w", ErrInvalid)
	}
	err := s.cleanupTx(ctx, "record checkout", func(tx *sql.Tx, now time.Time) error {
		id := s.newID()
		res, err := tx.ExecContext(ctx, `INSERT INTO managed_checkouts (id, path, repository, branch, base, creation, created_at, kept, reason)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (path) DO NOTHING`,
			id, c.Path, c.Repository, c.Branch, c.Base, c.Creation, now.UnixNano(), boolInt(c.Kept), c.Reason)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return refuse(fmt.Errorf("a checkout is already recorded at that path: %w", ErrInvalid))
		}
		c, err = checkoutByID(ctx, tx, id)
		return err
	})
	if err != nil {
		return ManagedCheckout{}, err
	}
	return c, nil
}

// ManagedCheckouts lists the checkouts of repository, or all when it is
// empty, in creation order, without retired and partially retired ones.
func (s *Store) ManagedCheckouts(ctx context.Context, repository string) ([]ManagedCheckout, error) {
	const op = "list checkouts"
	rows, err := s.db.QueryContext(ctx, listCheckouts, repository)
	if err != nil {
		return nil, storageError(op, err)
	}
	defer func() { _ = rows.Close() }()
	var out []ManagedCheckout
	for rows.Next() {
		c, err := scanCheckout(rows)
		if err != nil {
			return nil, storageError(op, err)
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, storageError(op, err)
	}
	return out, nil
}

// ManagedCheckoutByID returns a recorded checkout, retired or not.
func (s *Store) ManagedCheckoutByID(ctx context.Context, id string) (ManagedCheckout, error) {
	c, err := checkoutByID(ctx, s.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		return ManagedCheckout{}, fmt.Errorf("history: %w", ErrCheckoutNotManaged)
	}
	if err != nil {
		return ManagedCheckout{}, storageError("read checkout", err)
	}
	return c, nil
}

// SetCheckoutKept excludes a checkout from cleanup or releases it. Either
// way its countdown starts over.
func (s *Store) SetCheckoutKept(ctx context.Context, repository, path string, kept bool) error {
	return s.cleanupTx(ctx, "keep checkout", func(tx *sql.Tx, _ time.Time) error {
		res, err := tx.ExecContext(ctx, keepCheckout, boolInt(kept), repository, path)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return refuse(ErrCheckoutNotManaged)
		}
		return err
	})
}

// SaveCleanupPolicy saves the choices of p; the store assigns Revision and
// UpdatedAt. A changed choice restarts every countdown of the repository.
func (s *Store) SaveCleanupPolicy(ctx context.Context, p CleanupPolicy) (CleanupPolicy, error) {
	if p.Repository == "" || p.Grace < 0 {
		return CleanupPolicy{}, fmt.Errorf("history: invalid cleanup policy: %w", ErrInvalid)
	}
	err := s.cleanupTx(ctx, "save cleanup policy", func(tx *sql.Tx, now time.Time) error {
		saved, err := policyFor(ctx, tx, p.Repository)
		if err != nil {
			return err
		}
		p.Revision, p.UpdatedAt = saved.Revision, saved.UpdatedAt
		if p == saved && saved.Revision > 0 {
			return nil
		}
		p.Revision, p.UpdatedAt = saved.Revision+1, time.Unix(0, now.UnixNano())
		if _, err = tx.ExecContext(ctx, savePolicy, p.Repository, boolInt(p.Enabled), p.Target, int64(p.Grace),
			boolInt(p.DeleteBranch), boolInt(p.GitHub), p.GitHubRepository, p.Revision, now.UnixNano()); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE managed_checkouts SET eligible_since = NULL, eligible_key = '' WHERE repository = ?`, p.Repository)
		return err
	})
	if err != nil {
		return CleanupPolicy{}, err
	}
	return p, nil
}

// CleanupPolicyFor returns the policy of repository, disabled when none was saved.
func (s *Store) CleanupPolicyFor(ctx context.Context, repository string) (CleanupPolicy, error) {
	p, err := policyFor(ctx, s.db, repository)
	if err != nil {
		return CleanupPolicy{}, storageError("read cleanup policy", err)
	}
	return p, nil
}

// CleanupPolicies lists the enabled policies by repository.
func (s *Store) CleanupPolicies(ctx context.Context) ([]CleanupPolicy, error) {
	const op = "list cleanup policies"
	rows, err := s.db.QueryContext(ctx, selectPolicy+`WHERE enabled = 1 ORDER BY repository`)
	if err != nil {
		return nil, storageError(op, err)
	}
	defer func() { _ = rows.Close() }()
	var out []CleanupPolicy
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, storageError(op, err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, storageError(op, err)
	}
	return out, nil
}

// MarkCheckout records a check made at at. key identifies the facts that
// make the checkout eligible; an empty one means it is not. The countdown
// continues only for the same key and a clock that did not go back.
func (s *Store) MarkCheckout(ctx context.Context, id, key, reason string, at time.Time) (ManagedCheckout, error) {
	if at.IsZero() {
		return ManagedCheckout{}, fmt.Errorf("history: no check time: %w", ErrInvalid)
	}
	var c ManagedCheckout
	err := s.cleanupTx(ctx, "mark checkout", func(tx *sql.Tx, _ time.Time) error {
		var err error
		c, err = checkoutByID(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return refuse(ErrCheckoutNotManaged)
		}
		if err != nil {
			return err
		}
		at = time.Unix(0, at.UnixNano())
		switch {
		case key == "":
			c.EligibleSince = time.Time{}
		case c.Kept:
			return refuse(ErrCleanupChanged)
		case key != c.EligibleKey || at.Before(c.EligibleSince) || at.Before(c.CheckedAt):
			c.EligibleSince = at
		}
		c.EligibleKey, c.CheckedAt, c.Reason = key, at, reason
		_, err = tx.ExecContext(ctx, `UPDATE managed_checkouts SET eligible_since = ?, eligible_key = ?, checked_at = ?, reason = ? WHERE id = ?`,
			unixTime(c.EligibleSince), key, unixTime(at), reason, id)
		return err
	})
	if err != nil {
		return ManagedCheckout{}, err
	}
	return c, nil
}

// BeginRetirement records that retiring a checkout starts, only while its
// eligibility under key, the policy at policyRevision and the absence of
// pending work still hold. From its commit on, new work is refused.
func (s *Store) BeginRetirement(ctx context.Context, r CheckoutRetirement, policyRevision int64, key string) (CheckoutRetirement, error) {
	err := s.cleanupTx(ctx, "begin retirement", func(tx *sql.Tx, now time.Time) error {
		var path, repository string
		err := tx.QueryRowContext(ctx, retirableCheckout, r.CheckoutID, policyRevision, key, r.ID).Scan(&path, &repository)
		if errors.Is(err, sql.ErrNoRows) {
			return refuse(ErrCleanupChanged)
		}
		if err != nil {
			return err
		}
		if (r.Path != "" && r.Path != path) || (r.Repository != "" && r.Repository != repository) {
			return refuse(ErrCleanupChanged)
		}
		reason, err := pendingReason(ctx, tx, path)
		if err != nil {
			return err
		}
		if reason != "" {
			return refuse(fmt.Errorf("%s: %w", reason, ErrCleanupChanged))
		}
		if r.ID == "" {
			r.ID = s.newID()
		}
		if r.StartedAt.IsZero() {
			r.StartedAt = now
		}
		if _, err = tx.ExecContext(ctx, insertRetirement, r.ID, r.CheckoutID, repository, path, r.Recovery, r.Branch, r.Tip, r.Target, r.TargetCommit,
			r.Evidence, r.Proof, RetirementRetiring, boolInt(r.DeleteBranch), r.StartedAt.UnixNano(), r.StartedAt.UnixNano()); err != nil {
			return err
		}
		for _, step := range r.Steps {
			if err = addStep(ctx, tx, r.ID, step, now); err != nil {
				return err
			}
		}
		r, err = retirementByID(ctx, tx, r.ID)
		return err
	})
	if err != nil {
		return CheckoutRetirement{}, err
	}
	return r, nil
}

// RecordRetirementStep appends step and moves the retirement to state. An
// abandoned or restored retirement cannot block the workspace again; begin
// another one. Its checkout starts a fresh countdown.
func (s *Store) RecordRetirementStep(ctx context.Context, id string, step RetirementStep, state string) (CheckoutRetirement, error) {
	switch state {
	case RetirementRetiring, RetirementRetired, RetirementPartial, RetirementAbandoned, RetirementRestored:
	default:
		return CheckoutRetirement{}, fmt.Errorf("history: unknown retirement state: %w", ErrInvalid)
	}
	var r CheckoutRetirement
	err := s.cleanupTx(ctx, "record retirement step", func(tx *sql.Tx, now time.Time) error {
		saved, err := retirementByID(ctx, tx, id)
		if err != nil {
			return err
		}
		if blocksWork(state) && !blocksWork(saved.State) {
			return refuse(ErrCleanupChanged)
		}
		if step.At.IsZero() {
			step.At = now
		}
		if err = addStep(ctx, tx, id, step, now); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE checkout_retirements SET state = ?, updated_at = ? WHERE id = ?`, state, step.At.UnixNano(), id); err != nil {
			return err
		}
		if blocksWork(saved.State) && !blocksWork(state) {
			if _, err = tx.ExecContext(ctx, `UPDATE managed_checkouts SET eligible_since = NULL, eligible_key = '' WHERE id = ?`, saved.CheckoutID); err != nil {
				return err
			}
		}
		r, err = retirementByID(ctx, tx, id)
		return err
	})
	if err != nil {
		return CheckoutRetirement{}, err
	}
	return r, nil
}

// Retirements lists the retirements of repository, or all when it is empty,
// newest first.
func (s *Store) Retirements(ctx context.Context, repository string) ([]CheckoutRetirement, error) {
	out, err := retirements(ctx, s.db, repository, "", "")
	if err != nil {
		return nil, storageError("list retirements", err)
	}
	return out, nil
}

// RetiredWorkspace returns the retirement that refuses new work at or below
// path, if any.
func (s *Store) RetiredWorkspace(ctx context.Context, path string) (CheckoutRetirement, bool, error) {
	if path == "" {
		return CheckoutRetirement{}, false, fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	list, err := retirements(ctx, s.db, "", "", path)
	if err != nil {
		return CheckoutRetirement{}, false, storageError("read retirement", err)
	}
	if len(list) == 0 || !blocksWork(list[0].State) {
		return CheckoutRetirement{}, false, nil
	}
	return list[0], true, nil
}

// PendingWork says why unsettled or queued work keeps BeginRetirement from
// starting in workspace, or "" when nothing does.
func (s *Store) PendingWork(ctx context.Context, workspace string) (string, error) {
	if workspace == "" {
		return "", fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	reason, err := pendingReason(ctx, s.db, workspace)
	if err != nil {
		return "", storageError("read pending work", err)
	}
	return reason, nil
}

// WorkspaceRevision returns an opaque value that changes whenever a run or
// job of workspace is recorded or settles.
func (s *Store) WorkspaceRevision(ctx context.Context, workspace string) (string, error) {
	if workspace == "" {
		return "", fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	var revision string
	if err := s.db.QueryRowContext(ctx, workspaceRevision, workspace).Scan(&revision); err != nil {
		return "", storageError("read workspace revision", err)
	}
	return revision, nil
}

const (
	checkoutLocks = "checkouts"
	sweepLock     = checkoutLocks + "/sweep.lock"
	// checkoutWait bounds how long a user of a checkout waits for a
	// retirement attempt to end.
	checkoutWait = 10 * time.Second
)

func checkoutLock(path string) string {
	return fmt.Sprintf("%s/%x.lock", checkoutLocks, sha256.Sum256([]byte(path)))
}

// HoldCheckout marks the checkout at path as in use until release, also
// after the store is closed. Any number of holders coexist. It waits for a
// retirement attempt to end, then fails with ErrConflict.
func (s *Store) HoldCheckout(ctx context.Context, path string) (release func(), err error) {
	if err = s.checkoutLockDir(ctx); err != nil {
		return nil, err
	}
	f, err := lockShared(ctx, s.root, checkoutLock(path), checkoutWait, ErrConflict)
	if err != nil {
		return nil, err
	}
	return releaseLock(f), nil
}

// TryRetireCheckout excludes every holder of the checkout at path until
// release, or fails at once with ErrConflict.
func (s *Store) TryRetireCheckout(ctx context.Context, path string) (release func(), err error) {
	return s.tryCleanupLock(ctx, checkoutLock(path))
}

// TryCleanupSweep makes the caller the only sweeper of the data directory
// until release, or fails at once with ErrConflict.
func (s *Store) TryCleanupSweep(ctx context.Context) (release func(), err error) {
	return s.tryCleanupLock(ctx, sweepLock)
}

func (s *Store) tryCleanupLock(ctx context.Context, name string) (func(), error) {
	if err := s.checkoutLockDir(ctx); err != nil {
		return nil, err
	}
	f, err := lockTry(s.root, name)
	if err != nil {
		return nil, err
	}
	return releaseLock(f), nil
}

func (s *Store) checkoutLockDir(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("history: %w", err)
	}
	if err := s.root.MkdirAll(checkoutLocks, 0o700); err != nil {
		return fsError("cannot create the checkout lock directory", err)
	}
	return nil
}

// releaseLock unlocks before closing: a child forked meanwhile can share
// the descriptor, which would keep a merely closed lock held.
func releaseLock(f *os.File) func() {
	return sync.OnceFunc(func() {
		_ = unlock(f)
		_ = f.Close()
	})
}

const retiredTrigger = "callosum: workspace retired"

// refusedByRetirement reports whether err is the abort of a trigger of
// migration 0037.
func refusedByRetirement(err error) bool {
	se, ok := errors.AsType[*sqlite.Error](err)
	return ok && se.Code() == sqliteConstraintTrigger && strings.Contains(se.Error(), retiredTrigger)
}

func blocksWork(state string) bool {
	return state == RetirementRetiring || state == RetirementRetired || state == RetirementPartial
}

func pendingReason(ctx context.Context, q rowQuerier, workspace string) (string, error) {
	var reason string
	err := q.QueryRowContext(ctx, pendingWork, workspace).Scan(&reason)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return reason, err
}

func checkoutByID(ctx context.Context, q rowQuerier, id string) (ManagedCheckout, error) {
	return scanCheckout(q.QueryRowContext(ctx, selectCheckout+`WHERE c.id = ?`, id))
}

func scanCheckout(row rowScanner) (ManagedCheckout, error) {
	var c ManagedCheckout
	var created int64
	var since, checked sql.NullInt64
	err := row.Scan(&c.ID, &c.Path, &c.Repository, &c.Branch, &c.Base, &c.Creation, &created,
		&c.Kept, &since, &c.EligibleKey, &checked, &c.Reason)
	c.CreatedAt, c.EligibleSince, c.CheckedAt = time.Unix(0, created), nullTime(since), nullTime(checked)
	return c, err
}

func policyFor(ctx context.Context, q rowQuerier, repository string) (CleanupPolicy, error) {
	p, err := scanPolicy(q.QueryRowContext(ctx, selectPolicy+`WHERE repository = ?`, repository))
	if errors.Is(err, sql.ErrNoRows) {
		return CleanupPolicy{Repository: repository}, nil
	}
	return p, err
}

func scanPolicy(row rowScanner) (CleanupPolicy, error) {
	var p CleanupPolicy
	var grace, updated int64
	err := row.Scan(&p.Repository, &p.Enabled, &p.Target, &grace, &p.DeleteBranch, &p.GitHub, &p.GitHubRepository, &p.Revision, &updated)
	p.Grace, p.UpdatedAt = time.Duration(grace), time.Unix(0, updated)
	return p, err
}

func addStep(ctx context.Context, tx *sql.Tx, id string, step RetirementStep, now time.Time) error {
	if step.At.IsZero() {
		step.At = now
	}
	_, err := tx.ExecContext(ctx, insertRetirementStep, id, step.Name, step.Outcome, step.Detail, step.At.UnixNano())
	return err
}

func retirementByID(ctx context.Context, q rowQuerier, id string) (CheckoutRetirement, error) {
	if id == "" {
		return CheckoutRetirement{}, refuse(ErrRetirementNotFound)
	}
	list, err := retirements(ctx, q, "", id, "")
	if err != nil {
		return CheckoutRetirement{}, err
	}
	if len(list) == 0 {
		return CheckoutRetirement{}, refuse(ErrRetirementNotFound)
	}
	return list[0], nil
}

func retirements(ctx context.Context, q rowQuerier, repository, id, path string) ([]CheckoutRetirement, error) {
	rows, err := q.QueryContext(ctx, listRetirements, repository, id, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []CheckoutRetirement
	for rows.Next() {
		var r CheckoutRetirement
		var step RetirementStep
		var started, updated int64
		var at sql.NullInt64
		if err := rows.Scan(&r.ID, &r.CheckoutID, &r.Repository, &r.Path, &r.Recovery, &r.Branch, &r.Tip, &r.Target, &r.TargetCommit,
			&r.Evidence, &r.Proof, &r.State, &r.DeleteBranch, &started, &updated,
			&step.Name, &step.Outcome, &step.Detail, &at); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != r.ID {
			r.StartedAt, r.UpdatedAt = time.Unix(0, started), time.Unix(0, updated)
			out = append(out, r)
		}
		if at.Valid {
			step.At = nullTime(at)
			last := &out[len(out)-1]
			last.Steps = append(last.Steps, step)
		}
	}
	return out, rows.Err()
}

func unixTime(t time.Time) sql.NullInt64 {
	if t.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: t.UnixNano(), Valid: true}
}
