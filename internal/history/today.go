package history

import (
	"context"
	"database/sql"
	"time"
)

// TodayRun is one top-level run of any workspace, with its attribution.
type TodayRun struct {
	RunID, ConversationID, Workspace string
	AssistantID, AssistantName       string
	ProjectID, ProjectName           string
	ResponsibilityID, TriggerID      string
	// MainChat marks an assistant's own chat, which belongs to no project.
	MainChat bool
	Title    string
	// Tool is the unsettled operation of the run, or empty.
	Tool                               string
	StartedAt, LastActivityAt, EndedAt time.Time
	// Outcome is a Finish outcome, a recovery disposition or OutcomeUnfinished.
	Outcome string
	// Live reports whether an owner still holds an unfinished run.
	Live bool
}

// TodayQuestion is an unanswered question and the run that asked it.
type TodayQuestion struct {
	ID, Payload string
	Run         TodayRun
}

// Today is one consistent read of the work of every workspace. A failed
// source leaves its rows empty and sets its error.
type Today struct {
	Questions                       []TodayQuestion
	Open, Ended                     []TodayRun
	QuestionsErr, OpenErr, EndedErr error
}

const todayRunSelect = `
SELECT r.id, c.id, c.workspace,
       coalesce(a.id, ''), coalesce(a.name, ''), coalesce(p.id, ''), coalesce(p.name, ''),
       coalesce(duty.responsibility_id, ''), coalesce(duty.id, ''), chat.assistant_id IS NOT NULL,
       coalesce(nullif(settings.name, ''), titles.title, ''),
       coalesce((SELECT o.tool FROM operations o WHERE o.run_id = r.id AND o.decision = 'allowed' AND o.settled_at IS NULL
                 ORDER BY o.seq DESC LIMIT 1), ''),
       r.started_at,
       max(r.started_at,
           coalesce((SELECT max(max(q.started_at, coalesce(q.finished_at, 0))) FROM model_requests q WHERE q.run_id = r.id), 0),
           coalesce((SELECT max(max(o.started_at, coalesce(o.settled_at, 0))) FROM operations o WHERE o.run_id = r.id), 0)),
       coalesce(r.finished_at, rec.decided_at, 0), r.outcome, rec.disposition`

const todayRunJoin = `
JOIN conversations c ON c.id = r.conversation_id
LEFT JOIN recoveries rec ON rec.run_id = r.id
LEFT JOIN work_runs w ON w.run_id = r.id
LEFT JOIN conversation_settings settings ON settings.conversation_id = c.id
LEFT JOIN conversation_titles titles ON titles.conversation_id = c.id
LEFT JOIN runs initial ON initial.conversation_id = c.id AND initial.seq = 1
LEFT JOIN work_runs first_work ON first_work.run_id = initial.id
LEFT JOIN assistant_chats chat ON chat.conversation_id = c.id
LEFT JOIN assistant_work duty ON duty.id = (SELECT aw.id FROM assistant_work aw WHERE aw.run_id = r.id LIMIT 1)
LEFT JOIN project_work pw ON pw.id = (SELECT ar.work_id FROM project_agent_runs ar
                                      WHERE ar.run_id = r.id OR ar.request_id = w.client_request_id LIMIT 1)
LEFT JOIN project_workspaces attached ON attached.workspace = c.workspace
LEFT JOIN assistants a ON a.id = coalesce(duty.assistant_id, pw.assistant_id, chat.assistant_id)
LEFT JOIN projects p ON p.id = coalesce(pw.project_id, attached.project_id)`

const todayTopLevel = `
  AND first_work.side_of_run_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM delegations d WHERE d.child_run_id = r.id)
  AND NOT EXISTS (SELECT 1 FROM project_session_replies reply WHERE reply.run_id = r.id)`

const todayQuestions = todayRunSelect + `, uq.id, uq.payload
FROM user_questions uq JOIN runs r ON r.id = uq.run_id` + todayRunJoin + `
WHERE uq.closed = 0 AND uq.answer IS NULL AND r.outcome IS NULL AND rec.run_id IS NULL`

const todayOpen = todayRunSelect + `
FROM runs r` + todayRunJoin + `
WHERE r.outcome IS NULL AND rec.run_id IS NULL` + todayTopLevel

const todayEnded = todayRunSelect + `
FROM runs r` + todayRunJoin + `
WHERE (r.outcome IS NOT NULL OR rec.run_id IS NOT NULL)
  AND coalesce(r.finished_at, rec.decided_at) >= ?` + todayTopLevel + `
ORDER BY coalesce(r.finished_at, rec.decided_at) DESC, r.id
LIMIT ?`

// Today reads waiting questions, unfinished runs and at most limit runs
// that ended since the given time, newest first.
func (s *Store) Today(ctx context.Context, since time.Time, limit int) (Today, error) {
	// An owner records its outcome before it releases the lock. Probing
	// before the snapshot therefore never mistakes a finishing run for a dead one.
	dead, err := s.deadRuns(ctx)
	if err != nil {
		return Today{}, err
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Today{}, storageError("read today", err)
	}
	defer func() { _ = tx.Rollback() }()
	var t Today
	t.QuestionsErr = eachTodayRow(ctx, tx, "read waiting questions", todayQuestions, func(scan todayScan) error {
		var q TodayQuestion
		var err error
		q.Run, err = scan(&q.ID, &q.Payload)
		q.Run.Live = !dead[q.Run.RunID]
		t.Questions = append(t.Questions, q)
		return err
	})
	t.OpenErr = eachTodayRow(ctx, tx, "read active runs", todayOpen, func(scan todayScan) error {
		r, err := scan()
		r.Live = !dead[r.RunID]
		t.Open = append(t.Open, r)
		return err
	})
	t.EndedErr = eachTodayRow(ctx, tx, "read recent outcomes", todayEnded, func(scan todayScan) error {
		r, err := scan()
		t.Ended = append(t.Ended, r)
		return err
	}, since.UnixNano(), limit)
	if err := ctx.Err(); err != nil {
		return Today{}, storageError("read today", err)
	}
	return t, nil
}

func (s *Store) deadRuns(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.id, r.conversation_id FROM runs r
WHERE r.outcome IS NULL AND NOT EXISTS (SELECT 1 FROM recoveries rec WHERE rec.run_id = r.id)`)
	if err != nil {
		return nil, storageError("read unfinished runs", err)
	}
	defer func() { _ = rows.Close() }()
	dead := map[string]bool{}
	for rows.Next() {
		var run, conversation string
		if err := rows.Scan(&run, &conversation); err != nil {
			return nil, storageError("read unfinished runs", err)
		}
		live, err := s.live(conversation)
		if err != nil {
			return nil, err
		}
		dead[run] = !live
	}
	if err := rows.Err(); err != nil {
		return nil, storageError("read unfinished runs", err)
	}
	return dead, nil
}

type todayScan func(extra ...any) (TodayRun, error)

func eachTodayRow(ctx context.Context, tx *sql.Tx, op, query string, add func(todayScan) error, args ...any) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return storageError(op, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := add(func(extra ...any) (TodayRun, error) { return scanTodayRun(rows, extra) }); err != nil {
			return storageError(op, err)
		}
	}
	if err := rows.Err(); err != nil {
		return storageError(op, err)
	}
	return nil
}

func scanTodayRun(rows *sql.Rows, extra []any) (TodayRun, error) {
	var r TodayRun
	var started, active, ended int64
	var outcome, disposition sql.NullString
	err := rows.Scan(append([]any{
		&r.RunID, &r.ConversationID, &r.Workspace, &r.AssistantID, &r.AssistantName, &r.ProjectID, &r.ProjectName,
		&r.ResponsibilityID, &r.TriggerID, &r.MainChat, &r.Title,
		&r.Tool, &started, &active, &ended, &outcome, &disposition,
	}, extra...)...)
	r.StartedAt, r.LastActivityAt = time.Unix(0, started), time.Unix(0, active)
	if ended != 0 {
		r.EndedAt = time.Unix(0, ended)
	}
	r.Outcome = turnOutcome(outcome, disposition)
	return r, err
}
