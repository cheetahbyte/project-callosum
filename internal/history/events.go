package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

var (
	// ErrEventRuleNotFound means the rule is absent from this workspace.
	ErrEventRuleNotFound = errors.New("no event rule with that ID in this workspace")
	// ErrEventChanged refuses a different payload under a previously recorded key.
	ErrEventChanged = errors.New("the event key was already used for a different event")
	// ErrJobEndingUnknown means no reliable job outcome was recorded.
	ErrJobEndingUnknown = errors.New("the job lost its owner, so how it ended is unknown")
)

// Event dispositions describe a single delivery attempt.
const (
	EventUnmatched = "unmatched"
	EventMatched   = "matched"
	EventDuplicate = "duplicate"
	EventRefused   = "refused"
	EventStarted   = "started"
)

// EventRule matches a set of sources to one workspace responsibility.
type EventRule struct {
	ID, ResponsibilityID, Kind, Subject string
	Sources                             []string
	CreatedAt                           time.Time
}

// AssistantEvent is a normalized report keyed within its source.
type AssistantEvent struct {
	Source, Kind, Subject, Key, Link, Summary string
}

// EventDelivery records the result of matching an event to a rule.
type EventDelivery struct {
	AssistantEvent
	ID                                  int64
	RuleID, ResponsibilityID, TriggerID string
	Disposition, Reason                 string
	RunID, ConversationID               string
	DeliveredAt                         time.Time
}

func (s *Store) eventTx(ctx context.Context, op string, fn func(tx *sql.Tx, now int64) error) error {
	if err := s.poisoned(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("history: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.fail(op, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx, s.now().UnixNano()); err != nil {
		if r, ok := errors.AsType[*refusal](err); ok {
			return r.err
		}
		return s.fail(op, err)
	}
	if err := tx.Commit(); err != nil {
		return s.fail(op, err)
	}
	return nil
}

// AddEventRule registers a rule for an active responsibility in this workspace.
func (s *Store) AddEventRule(ctx context.Context, workspace string, rule EventRule) (EventRule, error) {
	err := s.eventTx(ctx, "add event rule", func(tx *sql.Tx, now int64) error {
		if _, err := activeResponsibility(ctx, sqldb.New(tx), workspace, rule.ResponsibilityID); err != nil {
			return err
		}
		rule.ID, rule.CreatedAt = s.newID(), time.Unix(0, now)
		if _, err := tx.ExecContext(ctx, `INSERT INTO assistant_event_rules (id, workspace, responsibility_id, kind, subject, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			rule.ID, workspace, rule.ResponsibilityID, rule.Kind, rule.Subject, now); err != nil {
			return err
		}
		for _, source := range rule.Sources {
			if _, err := tx.ExecContext(ctx, `INSERT INTO assistant_event_rule_sources (rule_id, source) VALUES (?, ?)`, rule.ID, source); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return EventRule{}, err
	}
	return rule, nil
}

// RemoveEventRule prevents new admissions without cancelling accepted runs.
func (s *Store) RemoveEventRule(ctx context.Context, workspace, id string) error {
	return s.eventTx(ctx, "remove event rule", func(tx *sql.Tx, _ int64) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM assistant_event_rules WHERE workspace = ? AND id = ?`, workspace, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err == nil && n == 0 {
			return refuse(fmt.Errorf("history: %w", ErrEventRuleNotFound))
		}
		return err
	})
}

// EventRules lists the rules in this workspace in creation order.
func (s *Store) EventRules(ctx context.Context, workspace string) (out []EventRule, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.responsibility_id, r.kind, r.subject, r.created_at, s.source
FROM assistant_event_rules r JOIN assistant_event_rule_sources s ON s.rule_id = r.id
WHERE r.workspace = ? ORDER BY r.created_at, r.id, s.source`, workspace)
	if err != nil {
		return nil, storageError("list event rules", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var r EventRule
		var created int64
		var source string
		if err := rows.Scan(&r.ID, &r.ResponsibilityID, &r.Kind, &r.Subject, &created, &source); err != nil {
			return nil, storageError("list event rules", err)
		}
		if len(out) == 0 || out[len(out)-1].ID != r.ID {
			r.CreatedAt = time.Unix(0, created)
			out = append(out, r)
		}
		last := &out[len(out)-1]
		last.Sources = append(last.Sources, source)
	}
	if err := rows.Err(); err != nil {
		return nil, storageError("list event rules", err)
	}
	return out, nil
}

// RecordEvent matches a source event and stores its deliveries together.
func (s *Store) RecordEvent(ctx context.Context, workspace string, e AssistantEvent) ([]EventDelivery, error) {
	var out []EventDelivery
	changed := false
	err := s.eventTx(ctx, "record event", func(tx *sql.Tx, now int64) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO assistant_events (id, workspace, source, kind, subject, dedupe_key, link, summary, received_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (workspace, source, dedupe_key) DO NOTHING`,
			s.newID(), workspace, e.Source, e.Kind, e.Subject, e.Key, e.Link, e.Summary, now); err != nil {
			return err
		}
		var eventID string
		saved := AssistantEvent{Source: e.Source, Key: e.Key}
		if err := tx.QueryRowContext(ctx, `SELECT id, kind, subject, link, summary FROM assistant_events WHERE workspace = ? AND source = ? AND dedupe_key = ?`,
			workspace, e.Source, e.Key).Scan(&eventID, &saved.Kind, &saved.Subject, &saved.Link, &saved.Summary); err != nil {
			return err
		}
		changed = saved != e
		switch {
		case changed:
			out = []EventDelivery{{Disposition: EventRefused, Reason: "event_changed"}}
		default:
			var err error
			if out, err = matchEvent(ctx, tx, workspace, e); err != nil {
				return err
			}
		}
		for i := range out {
			d := &out[i]
			d.AssistantEvent, d.DeliveredAt = saved, time.Unix(0, now)
			res, err := tx.ExecContext(ctx, `INSERT INTO assistant_event_deliveries (event_id, rule_id, responsibility_id, trigger_id, disposition, reason, delivered_at)
VALUES (?, ?, ?, ?, ?, ?, ?)`, eventID, d.RuleID, d.ResponsibilityID, d.TriggerID, d.Disposition, d.Reason, now)
			if err != nil {
				return err
			}
			if d.ID, err = res.LastInsertId(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if changed {
		return out, fmt.Errorf("history: %w", ErrEventChanged)
	}
	return out, nil
}

func matchEvent(ctx context.Context, tx *sql.Tx, workspace string, e AssistantEvent) ([]EventDelivery, error) {
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.responsibility_id
FROM assistant_event_rules r JOIN assistant_event_rule_sources s ON s.rule_id = r.id
WHERE r.workspace = ? AND s.source = ? AND r.kind = ? AND r.subject IN ('', ?) ORDER BY r.created_at, r.id`, workspace, e.Source, e.Kind, e.Subject)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []EventDelivery
	for rows.Next() {
		d := EventDelivery{Disposition: EventMatched}
		if err := rows.Scan(&d.RuleID, &d.ResponsibilityID); err != nil {
			return nil, err
		}
		d.TriggerID = fmt.Sprintf("event-%x", sha256.Sum256([]byte(strings.Join([]string{d.RuleID, e.Source, e.Key}, "\x00"))))
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		out = []EventDelivery{{Disposition: EventUnmatched}}
	}
	return out, nil
}

// EarlierEventPending reports whether a recent delivery of this trigger is awaiting admission.
func (s *Store) EarlierEventPending(ctx context.Context, d EventDelivery, since time.Time) (bool, error) {
	var pending bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assistant_event_deliveries
WHERE trigger_id = ? AND id < ? AND disposition = 'matched' AND delivered_at > ?)`, d.TriggerID, d.ID, since.UnixNano()).Scan(&pending)
	if err != nil {
		return false, storageError("read event deliveries", err)
	}
	return pending, nil
}

// BeginEventWork records a trigger for a matching event rule.
func (s *Store) BeginEventWork(ctx context.Context, workspace, ruleID, id, triggerID, requestID string) (WorkBrief, error) {
	var active bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM assistant_event_rules WHERE workspace = ? AND id = ?)`, workspace, ruleID).Scan(&active); err != nil {
		return WorkBrief{}, storageError("read event rule", err)
	}
	if !active {
		return WorkBrief{}, fmt.Errorf("history: %w", ErrEventRuleNotFound)
	}
	return s.BeginAssistantWork(ctx, workspace, id, triggerID, requestID)
}

// SettleEvent records the outcome of an admission attempt.
func (s *Store) SettleEvent(ctx context.Context, id int64, disposition, reason string) error {
	return s.eventTx(ctx, "settle event", func(tx *sql.Tx, _ int64) error {
		_, err := tx.ExecContext(ctx, `UPDATE assistant_event_deliveries SET disposition = ?, reason = ? WHERE id = ?`, disposition, reason, id)
		return err
	})
}

// EventDeliveries lists recent attempts in this workspace, newest first.
func (s *Store) EventDeliveries(ctx context.Context, workspace string, limit int) (out []EventDelivery, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.id, e.source, e.kind, e.subject, e.dedupe_key, e.link, e.summary,
    d.rule_id, d.responsibility_id, d.trigger_id, d.disposition, d.reason, d.delivered_at,
    coalesce(w.run_id, ''), coalesce(w.conversation_id, '')
FROM assistant_event_deliveries d
JOIN assistant_events e ON e.id = d.event_id
LEFT JOIN assistant_work w ON w.id = d.trigger_id AND d.disposition IN ('matched', 'duplicate', 'started')
WHERE e.workspace = ? ORDER BY d.id DESC LIMIT ?`, workspace, limit)
	if err != nil {
		return nil, storageError("list events", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var d EventDelivery
		var delivered int64
		if err := rows.Scan(&d.ID, &d.Source, &d.Kind, &d.Subject, &d.Key, &d.Link, &d.Summary,
			&d.RuleID, &d.ResponsibilityID, &d.TriggerID, &d.Disposition, &d.Reason, &delivered,
			&d.RunID, &d.ConversationID); err != nil {
			return nil, storageError("list events", err)
		}
		d.DeliveredAt = time.Unix(0, delivered)
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, storageError("list events", err)
	}
	return out, nil
}

// ReleasedJob checks for a recorded job ending and its originating request.
func (s *Store) ReleasedJob(ctx context.Context, workspace, id string) (rec JobRecord, requestID string, released bool, err error) {
	if rec, err = s.Job(ctx, workspace, id); err != nil {
		return rec, "", false, err
	}
	if !rec.Settled() {
		if !rec.Live {
			return rec, "", false, fmt.Errorf("history: %w", ErrJobEndingUnknown)
		}
		return rec, "", false, nil
	}
	live, err := s.jobLive(rec.ID)
	if err != nil || live {
		return rec, "", false, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT request_id FROM job_receipts WHERE job_id = ?`, rec.ID).Scan(&requestID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return rec, "", false, storageError("read job receipt", err)
	}
	return rec, requestID, true, nil
}
