package history

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Errors about assistants (spec 0021). Callers match them with errors.Is.
var (
	ErrAssistantNotFound       = errors.New("no assistant with that ID or name")
	ErrAssistantExists         = errors.New("an assistant with that name already exists")
	ErrResponsibilityNotFound  = errors.New("no responsibility with that ID for this assistant")
	ErrResponsibilityEnded     = errors.New("the responsibility has ended and admits no new work or memory")
	ErrResponsibilityElsewhere = errors.New("the responsibility belongs to a different workspace; use it from its workspace")
	ErrMemoryNotFound          = errors.New("no memory entry with that ID")
	ErrTriggerReused           = errors.New("the trigger ID was already used for another responsibility or request")
	// ErrForgetUnflushed reports a memory entry that is forgotten, while its
	// text may remain in the write-ahead log until a checkpoint succeeds.
	// Forgetting it again retries only the checkpoint.
	ErrForgetUnflushed = errors.New("the memory entry is forgotten, but its text stays in the write-ahead log until another process stops reading; forget it again to retry")
)

// Assistant is a persistent identity.
type Assistant struct {
	ID, Name  string
	CreatedAt time.Time
}

// Responsibility is an ongoing objective of an assistant in one workspace.
// EndedAt is zero while it is active.
type Responsibility struct {
	ID, AssistantID, Workspace, Objective string
	CreatedAt, EndedAt                    time.Time
}

// Ended reports whether the responsibility was ended.
func (r Responsibility) Ended() bool { return !r.EndedAt.IsZero() }

// Memory is an entry an assistant was told to remember. ResponsibilityID
// is empty for an entry scoped to the assistant. A forgotten entry is a
// tombstone: Text is empty and ForgottenAt is set.
type Memory struct {
	ID, AssistantID, ResponsibilityID string
	Text                              string
	CreatedAt, ForgottenAt            time.Time
}

// Forgotten reports whether the entry is a tombstone.
func (m Memory) Forgotten() bool { return !m.ForgottenAt.IsZero() }

// AssistantWork is one trigger of a responsibility and the agent run it
// started. RunID and ConversationID are empty until that trigger admits
// its run; Outcome is then empty too. Otherwise Outcome is the run's
// terminal outcome, its recovery disposition or OutcomeUnfinished, and
// Live reports whether an unfinished run's process still works on it.
type AssistantWork struct {
	ID, AssistantID, ResponsibilityID, RequestID string
	TriggeredAt                                  time.Time
	RunID, ConversationID                        string
	Outcome                                      string
	Live                                         bool
}

// WorkBrief is what a trigger starts its run from: the assistant, the
// responsibility, the memory in scope (the assistant's own entries and
// that responsibility's, without tombstones, oldest first) and the trigger.
type WorkBrief struct {
	Assistant      Assistant
	Responsibility Responsibility
	Memory         []Memory
	Work           AssistantWork
}

// ResponsibilityView is a responsibility with its memory, tombstones
// included, and its work, oldest first.
type ResponsibilityView struct {
	Responsibility
	Memory []Memory
	Work   []AssistantWork
}

// AssistantView is everything recorded about an assistant.
type AssistantView struct {
	Assistant        Assistant
	Memory           []Memory // scoped to the assistant, tombstones included
	Responsibilities []ResponsibilityView
}

// CreateAssistant records a new assistant with a unique name.
func (s *Store) CreateAssistant(ctx context.Context, name string) (Assistant, error) {
	if name == "" {
		return Assistant{}, fmt.Errorf("history: empty assistant name: %w", ErrInvalid)
	}
	var a Assistant
	err := s.writeTx(ctx, "create assistant", func(q *sqldb.Queries, now int64) error {
		rows, err := q.AssistantByName(ctx, name)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			if rows[0].ArchivedAt.Valid {
				return refuse(fmt.Errorf("%w: %w", ErrAssistantExists, ErrAssistantArchived))
			}
			return refuse(fmt.Errorf("history: %w", ErrAssistantExists))
		}
		a = Assistant{ID: s.newID(), Name: name, CreatedAt: time.Unix(0, now)}
		return q.InsertAssistant(ctx, sqldb.InsertAssistantParams{ID: a.ID, Name: name, CreatedAt: now})
	})
	return a, err
}

// Assistants lists the assistants by name.
func (s *Store) Assistants(ctx context.Context) ([]Assistant, error) {
	rows, err := s.q.ListAssistants(ctx)
	if err != nil {
		return nil, storageError("list assistants", err)
	}
	out := make([]Assistant, len(rows))
	for i, r := range rows {
		out[i] = assistantOf(r)
	}
	return out, nil
}

// AssistantByName returns the assistant called name.
func (s *Store) AssistantByName(ctx context.Context, name string) (Assistant, error) {
	rows, err := s.q.AssistantByName(ctx, name)
	if err != nil {
		return Assistant{}, storageError("read assistant", err)
	}
	if len(rows) == 0 {
		return Assistant{}, fmt.Errorf("history: %w", ErrAssistantNotFound)
	}
	if rows[0].ArchivedAt.Valid {
		return Assistant{}, fmt.Errorf("%w: %w", ErrAssistantNotFound, ErrAssistantArchived)
	}
	return assistantOf(rows[0]), nil
}

// Assign gives assistant a responsibility in workspace.
func (s *Store) Assign(ctx context.Context, assistantID, workspace, objective string) (Responsibility, error) {
	if workspace == "" || objective == "" {
		return Responsibility{}, fmt.Errorf("history: incomplete responsibility: %w", ErrInvalid)
	}
	var r Responsibility
	err := s.writeTx(ctx, "assign responsibility", func(q *sqldb.Queries, now int64) error {
		if _, err := getActiveAssistant(ctx, q, assistantID); err != nil {
			return err
		}
		r = Responsibility{ID: s.newID(), AssistantID: assistantID, Workspace: workspace, Objective: objective, CreatedAt: time.Unix(0, now)}
		return q.InsertResponsibility(ctx, sqldb.InsertResponsibilityParams{
			ID: r.ID, AssistantID: assistantID, Workspace: workspace, Objective: objective, CreatedAt: now,
		})
	})
	return r, err
}

// EndResponsibility ends responsibility id of workspace. Ending it again
// is ErrResponsibilityEnded. Its memory and work stay.
func (s *Store) EndResponsibility(ctx context.Context, workspace, id string) (Responsibility, error) {
	var r Responsibility
	err := s.writeTx(ctx, "end responsibility", func(q *sqldb.Queries, now int64) error {
		var err error
		if r, err = activeResponsibility(ctx, q, workspace, id); err != nil {
			return err
		}
		if _, err = q.EndResponsibility(ctx, sqldb.EndResponsibilityParams{EndedAt: nullInt(&now), ID: id}); err != nil {
			return err
		}
		if err = q.DeleteRepeat(ctx, id); err != nil {
			return err
		}
		r.EndedAt = time.Unix(0, now)
		return nil
	})
	return r, err
}

// Remember records text for an assistant, scoped to the assistant or, with
// responsibilityID, to one of its active responsibilities in workspace.
func (s *Store) Remember(ctx context.Context, workspace, assistantID, responsibilityID, text string) (Memory, error) {
	if strings.TrimSpace(text) == "" || !validMemoryMarkdown(text) {
		return Memory{}, fmt.Errorf("history: memory requires non-blank UTF-8 text up to %d bytes: %w", maxMemoryText, ErrInvalid)
	}
	var m Memory
	err := s.writeTx(ctx, "remember", func(q *sqldb.Queries, now int64) error {
		if _, err := getActiveAssistant(ctx, q, assistantID); err != nil {
			return err
		}
		if responsibilityID != "" {
			r, err := activeResponsibility(ctx, q, workspace, responsibilityID)
			if err != nil {
				return err
			}
			if r.AssistantID != assistantID {
				return refuse(fmt.Errorf("history: %w", ErrResponsibilityNotFound))
			}
		}
		m = Memory{ID: s.newID(), AssistantID: assistantID, ResponsibilityID: responsibilityID, Text: text, CreatedAt: time.Unix(0, now)}
		if err := q.InsertMemory(ctx, sqldb.InsertMemoryParams{
			ID: m.ID, AssistantID: assistantID, ResponsibilityID: nullString(responsibilityID), CreatedAt: now,
		}); err != nil {
			return err
		}
		d, name, err := s.note(ctx, q, m, true)
		if err != nil {
			return refuse(memoryFileError(m, err))
		}
		defer d.close()
		if err := d.publish(name, text); err != nil {
			return refuse(memoryFileError(m, err))
		}
		return nil
	})
	return m, err
}

// Forget removes the managed note (if any) and keeps a tombstone. For
// legacy SQL text, the store overwrites deleted content (secure_delete), then the write-ahead log is
// checkpointed, so the text is gone from the database files; when another
// reader blocks the checkpoint, the tombstone stands and
// ErrForgetUnflushed is returned. Forgetting a tombstone changes nothing
// and retries the checkpoint.
func (s *Store) Forget(ctx context.Context, id string) (Memory, error) {
	var m Memory
	err := s.writeTx(ctx, "forget", func(q *sqldb.Queries, now int64) error {
		rows, err := q.GetMemory(ctx, id)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return refuse(fmt.Errorf("history: %w", ErrMemoryNotFound))
		}
		m = memoryOf(rows[0])
		if m.Forgotten() {
			return nil
		}
		if !rows[0].Text.Valid {
			if err := s.removeMemory(ctx, q, m); err != nil {
				return refuse(err)
			}
		}
		m.Text, m.ForgottenAt = "", time.Unix(0, now)
		return q.ForgetMemory(ctx, sqldb.ForgetMemoryParams{ForgottenAt: nullInt(&now), ID: id})
	})
	if err != nil {
		return Memory{}, err
	}
	var busy, frames, done int
	if err := s.db.QueryRowContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done); err != nil {
		return m, storageError("checkpoint after forgetting", err)
	}
	if busy != 0 {
		return m, fmt.Errorf("history: %w", ErrForgetUnflushed)
	}
	return m, nil
}

// CheckActiveResponsibility reads whether id is active in workspace without recording work.
func (s *Store) CheckActiveResponsibility(ctx context.Context, workspace, id string) error {
	_, err := activeResponsibility(ctx, s.q, workspace, id)
	if r, ok := errors.AsType[*refusal](err); ok {
		return r.err
	}
	if err != nil {
		return storageError("read responsibility", err)
	}
	return nil
}

// BeginAssistantWork records trigger triggerID of responsibility id in
// workspace, whose run will use requestID, and returns its brief, in one
// transaction. It refuses an unknown responsibility, one of another
// workspace and an ended one before anything is recorded. A trigger ID
// recorded before for the same responsibility records nothing new: its
// brief names the run already accepted for requestID, if any.
func (s *Store) BeginAssistantWork(ctx context.Context, workspace, id, triggerID, requestID string) (WorkBrief, error) {
	return s.beginAssistantWork(ctx, workspace, id, triggerID, requestID, manualWork)
}

// BeginRepeatWork reads fresh scoped memory for a previously claimed occurrence.
func (s *Store) BeginRepeatWork(ctx context.Context, workspace, id, triggerID, requestID string) (WorkBrief, error) {
	return s.beginAssistantWork(ctx, workspace, id, triggerID, requestID, repeatWork)
}

// ErrCommitWorkClaimed means a watcher already attempted this occurrence.
var ErrCommitWorkClaimed = errors.New("commit occurrence already claimed; not retried")

// ClaimCommitWork records one occurrence before dispatch. An existing row
// without a run is not retried; one with a run returns its usual receipt.
func (s *Store) ClaimCommitWork(ctx context.Context, workspace, id, triggerID, requestID string) (WorkBrief, error) {
	return s.beginAssistantWork(ctx, workspace, id, triggerID, requestID, commitWork)
}

type assistantWorkMode uint8

const (
	manualWork assistantWorkMode = iota
	repeatWork
	commitWork
)

func (s *Store) beginAssistantWork(ctx context.Context, workspace, id, triggerID, requestID string, mode assistantWorkMode) (WorkBrief, error) {
	if triggerID == "" || requestID == "" {
		return WorkBrief{}, fmt.Errorf("history: incomplete trigger: %w", ErrInvalid)
	}
	var b WorkBrief
	err := s.writeTx(ctx, "record trigger", func(q *sqldb.Queries, now int64) error {
		r, err := activeResponsibility(ctx, q, workspace, id)
		if err != nil {
			return err
		}
		b.Responsibility = r
		if b.Assistant, err = getAssistant(ctx, q, r.AssistantID); err != nil {
			return err
		}
		if b.Work, err = recordTrigger(ctx, q, r, triggerID, requestID, now, mode); err != nil {
			return err
		}
		b.Memory, err = s.scopedAssistantMemory(ctx, q, r)
		return err
	})
	return b, err
}

func (s *Store) scopedAssistantMemory(ctx context.Context, q *sqldb.Queries, r Responsibility) ([]Memory, error) {
	return s.activeMemory(ctx, q, r.AssistantID, r.ID)
}

func (s *Store) activeMemory(ctx context.Context, q *sqldb.Queries, assistantID, responsibilityID string) ([]Memory, error) {
	rows, err := q.AssistantMemory(ctx, assistantID)
	if err != nil {
		return nil, err
	}
	var memory []Memory
	for _, row := range rows {
		if row.ForgottenAt.Valid || row.ResponsibilityID.Valid && row.ResponsibilityID.String != responsibilityID {
			continue
		}
		m, err := s.readMemory(ctx, q, row)
		if err != nil {
			return nil, refuse(err)
		}
		memory = append(memory, m)
	}
	return memory, nil
}

// recordTrigger inserts the trigger or returns the one recorded before.
func recordTrigger(ctx context.Context, q *sqldb.Queries, r Responsibility, triggerID, requestID string, now int64, mode assistantWorkMode) (AssistantWork, error) {
	recurring := mode == repeatWork
	rows, err := q.GetAssistantWork(ctx, triggerID)
	if err != nil {
		return AssistantWork{}, err
	}
	if len(rows) == 0 {
		if recurring {
			return AssistantWork{}, refuse(ErrRepeatInactive)
		}
		if err := assistantRequestUnused(ctx, q, requestID); err != nil {
			return AssistantWork{}, err
		}
		w := sqldb.AssistantWork{ID: triggerID, AssistantID: r.AssistantID, ResponsibilityID: r.ID, RequestID: requestID, TriggeredAt: now}
		err := q.InsertAssistantWork(ctx, sqldb.InsertAssistantWorkParams{
			ID: w.ID, AssistantID: w.AssistantID, ResponsibilityID: w.ResponsibilityID, RequestID: w.RequestID, TriggeredAt: now,
		})
		return workOf(w), err
	}
	w := rows[0]
	if w.ResponsibilityID != r.ID || w.RequestID != requestID {
		return AssistantWork{}, refuse(fmt.Errorf("history: %w", ErrTriggerReused))
	}
	if !w.RunID.Valid {
		if mode == commitWork {
			return AssistantWork{}, refuse(ErrCommitWorkClaimed)
		}
		if recurring != (w.Recurring != 0) {
			return AssistantWork{}, refuse(fmt.Errorf("history: %w", ErrTriggerReused))
		}
		if recurring {
			if err := repeatAdmission(ctx, q, w.ResponsibilityID, w.ID); err != nil {
				return AssistantWork{}, err
			}
		}
		if err := assistantRequestUnused(ctx, q, requestID); err != nil {
			return AssistantWork{}, err
		}
	}
	return workOf(w), nil
}

// A client request ID is a dedupe key, not proof of attribution.
func assistantRequestUnused(ctx context.Context, q *sqldb.Queries, requestID string) error {
	runs, err := q.WorkRunRequest(ctx, nullString(requestID))
	if err != nil {
		return err
	}
	steering, err := q.SteeringRequest(ctx, requestID)
	if err != nil {
		return err
	}
	if len(runs) != 0 || len(steering) != 0 {
		return refuse(fmt.Errorf("history: %w", ErrTriggerReused))
	}
	return nil
}

// assistantAdmission is checked again inside turn acceptance, which
// serializes it with EndResponsibility. Only a durable link can name a
// duplicate, even if an unrelated run matches the request ID and prompt.
func assistantAdmission(ctx context.Context, q *sqldb.Queries, workspace, conversation string, o Options) error {
	if conversation != "" || !o.Tools || o.SideOf != "" || o.HandoffOf != "" {
		return refuse(fmt.Errorf("history: assistant work starts a new agent run: %w", ErrInvalid))
	}
	rows, err := q.GetAssistantWork(ctx, o.AssistantTriggerID)
	if err != nil {
		return err
	}
	if len(rows) == 0 || rows[0].RequestID != o.ClientRequest {
		return refuse(fmt.Errorf("history: %w", ErrTriggerReused))
	}
	w := rows[0]
	if _, err = activeResponsibility(ctx, q, workspace, w.ResponsibilityID); err != nil {
		return err
	}
	if !w.RunID.Valid {
		if w.Recurring != 0 {
			if err = repeatAdmission(ctx, q, w.ResponsibilityID, w.ID); err != nil {
				return err
			}
		}
		return assistantRequestUnused(ctx, q, o.ClientRequest)
	}
	out, err := q.RunOutcome(ctx, w.RunID.String)
	if err != nil || len(out) == 0 {
		return errors.Join(err, errors.New("linked run missing"))
	}
	return refuse(&DuplicateError{
		RunID: w.RunID.String, ConversationID: w.ConversationID.String,
		Outcome: turnOutcome(out[0].Outcome, out[0].Disposition),
	})
}

// ViewAssistant returns everything recorded about assistant id, with the
// outcome of each trigger's run as the history records it. It records
// nothing; an unfinished run whose process died reads as unfinished and
// not live until a durable run recovers it.
func (s *Store) ViewAssistant(ctx context.Context, id string) (AssistantView, error) {
	a, err := getAssistant(ctx, s.q, id)
	if r, ok := errors.AsType[*refusal](err); ok {
		return AssistantView{}, r.err
	}
	if err != nil {
		return AssistantView{}, storageError("read assistant", err)
	}
	v := AssistantView{Assistant: a}
	resps, err := s.q.AssistantResponsibilities(ctx, id)
	if err != nil {
		return AssistantView{}, storageError("read responsibilities", err)
	}
	index := map[string]int{}
	for i, r := range resps {
		index[r.ID] = i
		v.Responsibilities = append(v.Responsibilities, ResponsibilityView{Responsibility: responsibilityOf(r)})
	}
	memory, err := s.q.AssistantMemory(ctx, id)
	if err != nil {
		return AssistantView{}, storageError("read memory", err)
	}
	for _, row := range memory {
		m, readErr := s.readMemory(ctx, s.q, row)
		if readErr != nil {
			return AssistantView{}, readErr
		}
		if m.ResponsibilityID == "" {
			v.Memory = append(v.Memory, m)
			continue
		}
		rv := &v.Responsibilities[index[m.ResponsibilityID]]
		rv.Memory = append(rv.Memory, m)
	}
	work, err := s.q.AssistantWorkList(ctx, id)
	if err != nil {
		return AssistantView{}, storageError("read assistant work", err)
	}
	for _, row := range work {
		w, err := s.workOutcome(ctx, row)
		if err != nil {
			return AssistantView{}, err
		}
		rv := &v.Responsibilities[index[w.ResponsibilityID]]
		rv.Work = append(rv.Work, w)
	}
	return v, nil
}

// AssistantWork returns trigger id with its run and outcome, as
// ViewAssistant shows it.
func (s *Store) AssistantWork(ctx context.Context, id string) (AssistantWork, error) {
	rows, err := s.q.GetAssistantWork(ctx, id)
	if err != nil {
		return AssistantWork{}, storageError("read assistant work", err)
	}
	if len(rows) == 0 {
		return AssistantWork{}, fmt.Errorf("history: no trigger with that ID: %w", ErrInvalid)
	}
	return s.workOutcome(ctx, rows[0])
}

// workOutcome adds the outcome of the run linked by acceptance. A legacy
// unlinked row cannot be distinguished from an unrelated matching request.
func (s *Store) workOutcome(ctx context.Context, row sqldb.AssistantWork) (AssistantWork, error) {
	w := workOf(row)
	if w.RunID == "" {
		return w, nil
	}
	out, err := s.q.RunOutcome(ctx, w.RunID)
	if err != nil || len(out) == 0 {
		return w, storageError("read assistant work", errors.Join(err, errors.New("linked run missing")))
	}
	w.ConversationID = out[0].ConversationID
	w.Outcome = turnOutcome(out[0].Outcome, out[0].Disposition)
	if w.Outcome == OutcomeUnfinished {
		if w.Live, err = s.live(w.ConversationID); err != nil {
			return w, err
		}
	}
	return w, nil
}

// getAssistant reads assistant id; a missing one is a refusal.
func getAssistant(ctx context.Context, q *sqldb.Queries, id string) (Assistant, error) {
	rows, err := q.GetAssistant(ctx, id)
	if err != nil {
		return Assistant{}, err
	}
	if len(rows) == 0 {
		return Assistant{}, refuse(fmt.Errorf("history: %w", ErrAssistantNotFound))
	}
	return assistantOf(rows[0]), nil
}

// activeResponsibility reads responsibility id and refuses it unless it
// belongs to workspace and is active.
func activeResponsibility(ctx context.Context, q *sqldb.Queries, workspace, id string) (Responsibility, error) {
	rows, err := q.GetResponsibility(ctx, id)
	if err != nil {
		return Responsibility{}, err
	}
	if len(rows) == 0 {
		return Responsibility{}, refuse(fmt.Errorf("history: %w", ErrResponsibilityNotFound))
	}
	r := responsibilityOf(rows[0])
	switch {
	case r.Workspace != workspace:
		return r, refuse(fmt.Errorf("history: %w", ErrResponsibilityElsewhere))
	case r.Ended():
		return r, refuse(fmt.Errorf("history: %w", ErrResponsibilityEnded))
	}
	return r, nil
}

func assistantOf(r sqldb.Assistant) Assistant {
	return Assistant{ID: r.ID, Name: r.Name, CreatedAt: time.Unix(0, r.CreatedAt)}
}

func responsibilityOf(r sqldb.AssistantResponsibility) Responsibility {
	return Responsibility{
		ID: r.ID, AssistantID: r.AssistantID, Workspace: r.Workspace, Objective: r.Objective,
		CreatedAt: time.Unix(0, r.CreatedAt), EndedAt: timeOf(r.EndedAt),
	}
}

func memoryOf(r sqldb.AssistantMemory) Memory {
	return Memory{
		ID: r.ID, AssistantID: r.AssistantID, ResponsibilityID: r.ResponsibilityID.String, Text: r.Text.String,
		CreatedAt: time.Unix(0, r.CreatedAt), ForgottenAt: timeOf(r.ForgottenAt),
	}
}

func workOf(r sqldb.AssistantWork) AssistantWork {
	return AssistantWork{
		ID: r.ID, AssistantID: r.AssistantID, ResponsibilityID: r.ResponsibilityID, RequestID: r.RequestID,
		TriggeredAt: time.Unix(0, r.TriggeredAt), RunID: r.RunID.String, ConversationID: r.ConversationID.String,
	}
}
