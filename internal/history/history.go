package history

//go:generate sqlc generate -f ../../sqlc.yaml

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"modernc.org/sqlite"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
)

var (
	ErrInvalid     = errors.New("invalid history request")
	ErrNotFound    = errors.New("no conversation with that ID in this working directory")
	ErrAmbiguous   = errors.New("conversation ID prefix matches more than one conversation; use more characters")
	ErrMismatch    = errors.New("saved work has a different endpoint, upstream or model")
	ErrConflict    = errors.New("conversation is in use by another callosum process; wait for it to finish and retry")
	ErrBusy        = errors.New("history storage is busy; retry shortly")
	ErrUnreadable  = errors.New("history database is unreadable or not a Callosum database; it was left unchanged")
	ErrUnsupported = errors.New("history database was written by a newer callosum; upgrade callosum to read it")
	ErrStorage     = errors.New("history storage failed")
	ErrDiverged    = errors.New("history database has a schema from a development build of callosum that this version cannot reconcile; it was left unchanged")

	ErrRunNotFound   = errors.New("no run with that ID")
	ErrRunAmbiguous  = errors.New("run ID prefix matches more than one run; use more characters")
	ErrNoWorkHistory = errors.New("run was recorded before work history existed")
	ErrNotActive     = errors.New("run is not active: it finished, was recovered, or its process is gone")
	ErrRunWorkspace  = errors.New("run belongs to a different workspace; use it from its workspace")
	ErrRequestReused = errors.New("request ID was already used for other input")
)

const OutcomeUnfinished = "unfinished"

const (
	dbName    = "history.db"
	appID     = 0x43414c4f
	idLen     = 32
	minPrefix = 4
	openWait  = 10 * time.Second
	turnWait  = 500 * time.Millisecond
)

var outcomes = map[string]bool{"completed": true, "incomplete": true, "cancelled": true, "failed": true}

//go:embed migrations/*.sql
var migrationFS embed.FS

var migrations = func() []string {
	names, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		panic(err)
	}
	sort.Strings(names)
	out := make([]string, len(names))
	for i, n := range names {
		b, err := migrationFS.ReadFile(n)
		if err != nil {
			panic(err)
		}
		out[i] = string(b)
	}
	return out
}()

type Binding struct {
	Workspace, Endpoint, Upstream, Model string
}

type Summary struct {
	ID      string
	State   string
	Updated time.Time
}

type Turn struct {
	RunID          string
	Prompt, Answer string
	Notification   bool
	Attachments    []attachment.File
	Outcome        string
	Retained       bool
	Replies        []Reply
	Snapshot       string
	Steering       []Steering
	Notices        []TurnNotice
	Checkpoint     string
}

type Options struct {
	Name, LaunchChoice, Machine, MachineChoice string
	CheckMachine                               bool
	PreviousMachine                            string
	Tools                                      bool
	Retain                                     bool
	ClientRequest                              string
	Attachments                                []attachment.File
	ExpectedRunID                              string
	ModelChoice                                *ModelTarget
	Effort                                     string
	ContextWindow                              int
	ProjectTurnWorkID                          string
	ProjectAssignmentWorkID                    string
	ContinuationReport                         string
	ProjectSessionReplyTo                      string
	ProjectChatWorkID                          string
	AssistantChatID                            string
	AssistantTriggerID                         string
	QueuedMessageID                            string
	AssistantRoute                             *AssistantRoute
	Check                                      func(prior []Turn, snapshot string) error
	SideOf                                     string
	SideKind                                   string
	SideEnded                                  bool
	Delegation                                 *Policy
	HandoffOf                                  string
	HandoffModel                               bool
	HandoffSummary                             string
}

type DuplicateError struct {
	RunID, ConversationID string
	Outcome               string
}

func (e *DuplicateError) Error() string {
	return "history: request ID was already accepted as run " + e.RunID
}

type RunError struct {
	RunID, Reason string
}

func (e *RunError) Error() string {
	return "history: run " + e.RunID + ": " + e.Reason
}

type Store struct {
	root     *os.Root
	db       *sql.DB
	q        *sqldb.Queries
	now      func() time.Time
	newID    func() string
	instance string
	failed   atomic.Bool
	fault    func(op string) error

	closeOnce sync.Once
	closeErr  error
}

type Pending struct {
	Continuation     *ContinuationPlan
	ID, RunID        string
	Prior            []Turn
	Unknown          []UnknownOperation
	Recovered        []Recovery
	HandoffOf        string
	SwitchedFrom     string
	FollowsRunID     string
	SideOf, SideKind string
	Snapshot         string
	assistantContext string
	Depth            int
	AllowsDelegation bool
	ParentRunID      string
	Tools            bool

	storageRow string
	handoff    HandoffSizes
	policy     *Policy
	root       string
	sideConv   string
	sideAgent  string
	s          *Store
	lock       *os.File
	retain     bool
	finished   bool
}

func Open(ctx context.Context, dir string) (*Store, error) {
	return openWith(ctx, dir, migrations)
}

func openWith(ctx context.Context, dir string, migs []string) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("history: no data directory: %w", ErrInvalid)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("history: data directory: %w", ErrInvalid)
	}
	if err = os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // G703: the path is the caller's trusted data directory
		return nil, fsError("cannot create the data directory", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fsError("cannot open the data directory", err)
	}
	s, err := openRoot(ctx, root, migs)
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return s, nil
}

func openRoot(ctx context.Context, root *os.Root, migs []string) (*Store, error) {
	if err := root.MkdirAll("turns", 0o700); err != nil {
		return nil, fsError("cannot create the data directory", err)
	}
	lock, err := lockWait(ctx, root, "open.lock", openWait, ErrBusy)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()

	f, err := openCreate(root, dbName)
	if err != nil {
		return nil, fsError("cannot open the history database", err)
	}
	if err = f.Close(); err != nil {
		return nil, fsError("cannot open the history database", err)
	}
	path := filepath.Join(root.Name(), dbName)
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_pragma=secure_delete(1)&_pragma=cache_size(-512)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, storageError("open", err)
	}
	db.SetMaxIdleConns(1)
	db.SetConnMaxIdleTime(30 * time.Second)
	if err := migrate(ctx, db, migs); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{root: root, db: db, q: sqldb.New(db), now: time.Now, newID: randomID, instance: randomID()}, nil
}

func migrate(ctx context.Context, db *sql.DB, migs []string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return storageError("open", err)
	}
	defer func() { _ = conn.Close() }()
	var version, app, objects int
	if err := conn.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return storageError("read schema version", err)
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA application_id").Scan(&app); err != nil {
		return storageError("read schema version", err)
	}
	if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil {
		return storageError("read schema", err)
	}
	switch {
	case version == 0 && objects > 0, version > 0 && app != appID:
		return fmt.Errorf("history: %w", ErrUnreadable)
	case version > len(migs):
		return fmt.Errorf("history: schema version %d: %w", version, ErrUnsupported)
	}
	held := -1
	if version == contestedVersion && len(migs) >= sharedVersion {
		h, err := contestedMigration(ctx, conn, migs)
		if err != nil {
			return err
		}
		held = h
	}
	updated, upgradeErr := reconcileWorkspacePreview(ctx, conn, migs, version)
	if upgradeErr != nil {
		return upgradeErr
	}
	version = updated
	if _, err := conn.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		return storageError("set journal mode", err)
	}
	if held > contestedVersion-1 {
		if err := reconcile(ctx, conn, migs, held); err != nil {
			return err
		}
		version = sharedVersion
	}
	for i := version; i < len(migs); i++ {
		if err := applyMigration(ctx, conn, i, migs[i]); err != nil {
			return storageError(fmt.Sprintf("migrate to schema version %d", i+1), err)
		}
	}
	return nil
}

func applyMigration(ctx context.Context, conn *sql.Conn, i int, stmt string) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version != i {
		return errors.New("schema changed concurrently")
	}
	if _, err := tx.ExecContext(ctx, stmt); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d; PRAGMA application_id = %d", i+1, appID)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		err := s.db.Close()
		rootErr := s.root.Close()
		switch {
		case err != nil:
			s.closeErr = storageError("close", err)
		case rootErr != nil:
			s.closeErr = fsError("cannot close the data directory", rootErr)
		}
	})
	return s.closeErr
}

func (s *Store) Failed() bool { return s.failed.Load() }

func (s *Store) poisoned() error {
	if s.failed.Load() {
		return fmt.Errorf("history: an earlier write failed; this process records nothing more: %w", ErrStorage)
	}
	return nil
}

type refusal struct{ err error }

func (r *refusal) Error() string { return r.err.Error() }

func refuse(err error) error { return &refusal{err} }

func refuseRunError(err error) error {
	var re *RunError
	if errors.As(err, &re) {
		return refuse(err)
	}
	return err
}

func (s *Store) writeTx(ctx context.Context, op string, fn func(q *sqldb.Queries, now int64) error) error {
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
	if err := fn(s.q.WithTx(tx), s.now().UnixNano()); err != nil {
		var r *refusal
		switch {
		case errors.As(err, &r):
			return r.err
		case errors.Is(err, ErrInvalid):
			return err
		case reusedByAutomation(err):
			return reused()
		case refusedByQueue(err):
			return fmt.Errorf("history: %w", ErrQueuePending)
		case refusedByRetirement(err):
			return fmt.Errorf("history: %w", ErrWorkspaceRetired)
		}
		return s.fail(op, err)
	}
	if s.fault != nil {
		if err := s.fault(op); err != nil {
			return s.fail(op, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return s.fail(op, err)
	}
	return nil
}

func (s *Store) fail(op string, err error) error {
	s.failed.Store(true)
	if errors.Is(err, ErrStorage) || errors.Is(err, ErrBusy) || errors.Is(err, ErrUnreadable) {
		return err
	}
	return storageError(op, err)
}

func (s *Store) List(ctx context.Context, workspace string) ([]Summary, error) {
	if workspace == "" {
		return nil, fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	rows, err := s.q.ListConversations(ctx, workspace)
	if err != nil {
		return nil, storageError("list conversations", err)
	}
	out := make([]Summary, len(rows))
	for i, r := range rows {
		out[i] = Summary{ID: r.ID, State: turnOutcome(r.Outcome, r.Disposition), Updated: time.Unix(0, r.UpdatedAt)}
	}
	return out, nil
}

func (s *Store) Show(ctx context.Context, workspace, id string) ([]Turn, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	return turns(ctx, s.q, id)
}

func (s *Store) Resolve(ctx context.Context, workspace, id string) (string, error) {
	return s.resolve(ctx, workspace, id)
}

func (s *Store) BoundModel(ctx context.Context, workspace, id string) (conversation, model string, err error) {
	conversation, b, _, err := s.BoundTarget(ctx, workspace, id)
	return conversation, b.Model, err
}

func (s *Store) BoundTarget(ctx context.Context, workspace, id string) (string, Binding, string, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return "", Binding{}, "", err
	}
	c, err := s.q.LatestConversationTarget(ctx, id)
	if err != nil {
		return "", Binding{}, "", storageError("read conversation", err)
	}
	return id, Binding{Workspace: c.Workspace, Endpoint: c.Endpoint, Upstream: c.Upstream, Model: c.Model}, c.Effort, nil
}

func (s *Store) Begin(ctx context.Context, b Binding, id, prompt string, o Options) (*Pending, error) {
	switch {
	case b.Workspace == "" || b.Endpoint == "" || b.Upstream == "" || b.Model == "":
		return nil, fmt.Errorf("history: incomplete binding: %w", ErrInvalid)
	case prompt == "":
		return nil, fmt.Errorf("history: empty prompt: %w", ErrInvalid)
	case o.ClientRequest == "" || !isLabel(o.ClientRequest):
		return nil, fmt.Errorf("history: invalid request ID: %w", ErrInvalid)
	case o.AssistantRoute != nil && (id == "" || o.AssistantTriggerID != "" || !o.Tools || o.SideOf != "" || o.HandoffOf != ""):
		return nil, fmt.Errorf("history: assistant continuation must continue an agent conversation: %w", ErrInvalid)
	case o.ProjectSessionReplyTo != "" && (id == "" || (o.ProjectTurnWorkID == "") == (o.AssistantChatID == "") || o.Tools || o.SideOf != "" || o.HandoffOf != ""):
		return nil, fmt.Errorf("history: session reporting requires a tool-free project or assistant chat continuation: %w", ErrInvalid)
	case o.Delegation != nil && (o.Delegation.Admit == nil || o.Delegation.Spend == nil):
		return nil, fmt.Errorf("history: incomplete delegation policy: %w", ErrInvalid)
	}
	o.ClientRequest = requestid.Key(ctx, o.ClientRequest)
	if err := s.poisoned(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("history: %w", err)
	}
	isNew := id == ""
	id, side, err := s.unused(ctx, b, id, prompt, &o)
	if err != nil {
		return nil, err
	}
	agent := randomID()
	if o.SideOf != "" {
		if agent, err = s.sideTarget(b, side, o.SideEnded); err != nil {
			return nil, err
		}
	}
	if isNew {
		id = s.newID()
	}
	// An owner holds the lock for its whole run; an inspection probe or a
	// recovery sweep holds it only briefly, so wait out such holders.
	lock, err := lockWait(ctx, s.root, "turns/"+id+".lock", turnWait, ErrConflict)
	if err != nil {
		return nil, err
	}
	release, err := s.lockSource(ctx, o.HandoffOf)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	defer release()
	p := &Pending{
		ID: id, RunID: randomID(), storageRow: randomID(), SideOf: o.SideOf, SideKind: o.SideKind, sideConv: side.ConversationID,
		HandoffOf: o.HandoffOf, s: s, lock: lock, retain: o.Retain, Tools: o.Tools,
	}
	if o.Delegation != nil {
		p.policy, p.root, p.AllowsDelegation = o.Delegation, p.RunID, true
	}
	if err := s.accept(ctx, p, b, isNew, prompt, agent, o); err != nil {
		_ = lock.Close()
		return nil, err
	}
	return p, nil
}

func (s *Store) Duplicate(ctx context.Context, b Binding, id, prompt string, o Options) error {
	if o.ClientRequest == "" {
		return nil
	}
	if !isLabel(o.ClientRequest) {
		return fmt.Errorf("history: invalid request ID: %w", ErrInvalid)
	}
	o.ClientRequest = requestid.Key(ctx, o.ClientRequest)
	_, _, err := s.unused(ctx, b, id, prompt, &o)
	return err
}

func (s *Store) unused(ctx context.Context, b Binding, id, prompt string, o *Options) (string, sqldb.SideTargetRow, error) {
	id, err := s.targets(ctx, b.Workspace, id, o)
	if err != nil {
		return "", sqldb.SideTargetRow{}, err
	}
	side, err := s.sideRun(ctx, o)
	if err != nil {
		return "", sqldb.SideTargetRow{}, err
	}
	refused, err := duplicate(ctx, s.q, b, id, prompt, *o, side.ConversationID)
	if err != nil {
		return "", sqldb.SideTargetRow{}, storageError("check request ID", err)
	}
	if refused != nil {
		return "", sqldb.SideTargetRow{}, refused
	}
	return id, side, nil
}

func (s *Store) targets(ctx context.Context, workspace, id string, o *Options) (string, error) {
	switch {
	case id != "" && (o.SideOf != "" || o.HandoffOf != ""):
		return "", fmt.Errorf("history: a side question or handoff starts a new conversation: %w", ErrInvalid)
	case o.SideOf != "" && o.HandoffOf != "":
		return "", fmt.Errorf("history: a handoff is not a side run: %w", ErrInvalid)
	}
	var err error
	if o.ExpectedRunID != "" && len(id) != idLen {
		return "", fmt.Errorf("history: a pinned turn needs an exact conversation ID: %w", ErrInvalid)
	}
	if id != "" {
		if id, err = s.resolve(ctx, workspace, id); err != nil {
			return "", err
		}
	}
	if o.HandoffOf != "" {
		if o.HandoffOf, err = s.resolve(ctx, workspace, o.HandoffOf); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (s *Store) lockSource(ctx context.Context, conv string) (func(), error) {
	if conv == "" {
		return func() {}, nil
	}
	lock, err := lockWait(ctx, s.root, "turns/"+conv+".lock", turnWait, ErrHandoffLive)
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}

func (s *Store) sideRun(ctx context.Context, o *Options) (sqldb.SideTargetRow, error) {
	if o.SideOf == "" {
		if o.SideKind != "" {
			return sqldb.SideTargetRow{}, fmt.Errorf("history: a side kind needs a run: %w", ErrInvalid)
		}
		return sqldb.SideTargetRow{}, nil
	}
	if o.SideKind == "" {
		o.SideKind = SideQuestion
	}
	if o.SideKind != SideQuestion && o.SideKind != SideFollowUp {
		return sqldb.SideTargetRow{}, fmt.Errorf("history: unknown side kind: %w", ErrInvalid)
	}
	var err error
	if o.SideOf, err = s.resolveRun(ctx, o.SideOf); err != nil {
		return sqldb.SideTargetRow{}, err
	}
	t, err := s.q.SideTarget(ctx, o.SideOf)
	if errors.Is(err, sql.ErrNoRows) {
		return t, fmt.Errorf("history: %w", ErrNoWorkHistory)
	}
	if err != nil {
		return t, storageError("read run", err)
	}
	return t, nil
}

func (s *Store) sideTarget(b Binding, t sqldb.SideTargetRow, ended bool) (string, error) {
	switch {
	case t.Workspace != b.Workspace:
		return "", fmt.Errorf("history: %w", ErrRunWorkspace)
	case t.Endpoint != b.Endpoint || t.Upstream != b.Upstream || t.Model != b.Model:
		return "", fmt.Errorf("history: %w", ErrMismatch)
	case ended:
		return t.AgentID, nil
	case t.Outcome.Valid || t.Decided:
		return "", fmt.Errorf("history: %w", ErrNotActive)
	}
	live, err := s.live(t.ConversationID)
	if err != nil {
		return "", err
	}
	if !live {
		return "", fmt.Errorf("history: %w", ErrNotActive)
	}
	return t.AgentID, nil
}

func duplicate(ctx context.Context, q *sqldb.Queries, b Binding, id, prompt string, o Options, sideConv string) (refused, err error) {
	if o.AssistantRoute != nil {
		return assistantFollowUpDuplicate(ctx, q, b, o.AssistantRoute.ResponsibilityID, prompt, o)
	}
	if o.AssistantTriggerID != "" {
		err = assistantAdmission(ctx, q, b.Workspace, id, o)
		if r, ok := errors.AsType[*refusal](err); ok {
			return r.err, nil
		}
		return nil, err
	}
	steering, err := q.SteeringRequest(ctx, o.ClientRequest)
	if err != nil {
		return nil, err
	}
	if len(steering) > 0 {
		return fmt.Errorf("history: %w: %w", ErrRequestReused, ErrInvalid), nil
	}
	rows, err := q.ClientRequest(ctx, nullString(o.ClientRequest))
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	r := rows[0]
	kind, ref := requestTarget(id, o, sideConv)
	storedKind, storedRef := storedTarget(r)
	// A resend of the first standalone chat turn now sees the accepted chat.
	if o.AssistantChatID != "" && kind == targetResume && storedKind == targetNew && id == r.ConversationID {
		storedKind, storedRef = kind, ref
	}
	if r.Workspace != b.Workspace || kind != storedKind || ref != storedRef || r.Prompt != prompt ||
		(o.ExpectedRunID != "" && r.FollowsRunID.String != o.ExpectedRunID && (o.ProjectTurnWorkID == "" || o.ModelChoice == nil)) {
		return reused(), nil
	}
	if refused, err := checkSessionReceipt(ctx, q, r, o); err != nil || refused != nil {
		return refused, err
	}
	if refused, err := checkRequestModelChoice(ctx, q, r.ID, b.Endpoint, o); err != nil || refused != nil {
		return refused, err
	}
	if same, err := sameAttachments(ctx, q, r.ID, o.Attachments); err != nil || !same {
		return reused(), err
	}
	return &DuplicateError{RunID: r.ID, ConversationID: r.ConversationID, Outcome: turnOutcome(r.Outcome, r.Disposition)}, nil
}

func checkRequestModelChoice(ctx context.Context, q *sqldb.Queries, run, endpoint string, o Options) (refused, err error) {
	if o.ModelChoice == nil {
		return nil, nil
	}
	original, err := q.RunRequestModelChoice(ctx, run)
	if err != nil {
		return nil, err
	}
	if !matchesRequestModelChoice(original, endpoint, o) {
		return reused(), nil
	}
	return nil, nil
}

// A legacy receipt can only check explicit fields against its actual target.
// A current receipt checks the choices themselves, including omissions.
func matchesRequestModelChoice(r sqldb.RunRequestModelChoiceRow, endpoint string, o Options) bool {
	if endpoint != "" && endpoint != r.Endpoint {
		return false
	}
	choice := o.ModelChoice
	if r.RequestedModel.Valid {
		return choice.Upstream == r.RequestedUpstream.String && choice.Model == r.RequestedModel.String &&
			choice.Effort == r.RequestedEffort.String && o.ExpectedRunID == r.ExpectedRunID.String
	}
	return (choice.Upstream == "" || choice.Upstream == r.Upstream) && (choice.Model == "" || choice.Model == r.Model) &&
		(choice.Effort == "" || choice.Effort == "default" && r.Effort == "" || choice.Effort == r.Effort)
}

const (
	targetNew     = "new"
	targetResume  = "resume"
	targetAsk     = "ask"
	targetHandoff = "handoff"
)

func requestTarget(id string, o Options, sideConv string) (kind, ref string) {
	switch {
	case o.SideOf != "" && o.SideKind == SideFollowUp:
		return targetResume, sideConv
	case o.SideOf != "":
		return targetAsk, o.SideOf
	case o.HandoffOf != "":
		return targetHandoff, o.HandoffOf
	case id == "":
		return targetNew, ""
	}
	return targetResume, id
}

func storedTarget(r sqldb.ClientRequestRow) (kind, ref string) {
	switch {
	case r.Seq > 1:
		return targetResume, r.ConversationID
	case r.SideKind.String == SideFollowUp:
		return targetResume, r.SideOfConversation.String
	case r.SideOfRunID.Valid:
		return targetAsk, r.SideOfRunID.String
	case r.HandoffOf.Valid:
		return targetHandoff, r.HandoffOf.String
	}
	return targetNew, ""
}

func (s *Store) accept(ctx context.Context, p *Pending, b Binding, isNew bool, prompt, agent string, o Options) error {
	return s.writeTx(ctx, "accept turn", func(q *sqldb.Queries, now int64) error {
		target := p.ID
		if isNew {
			target = ""
		}
		refused, err := duplicate(ctx, q, b, target, prompt, o, p.sideConv)
		if err != nil {
			return err
		}
		if refused != nil {
			return refuse(refused)
		}
		if err = checkProjectAdmission(ctx, q, target, o); err != nil {
			return err
		}
		if err = s.prepareTurnConversation(ctx, q, p, b, now, isNew, o); err != nil {
			return err
		}
		if err = p.startQueued(ctx, q, prompt, o.QueuedMessageID, now); err != nil {
			return err
		}
		if err = s.prepareAssistantChat(ctx, q, p, target, o.AssistantChatID); err != nil {
			return err
		}
		workID, err := s.prepareAssistantWork(ctx, q, b.Workspace, p, o, now)
		if err != nil {
			return err
		}
		if len(p.Prior) > 0 {
			if p.Prior, err = compacted(ctx, q, p.ID, p.Prior); err != nil {
				return err
			}
		}
		if err := p.checkContext(ctx, q, o); err != nil {
			return err
		}
		if err := s.insertRun(ctx, q, p, b.Workspace, prompt, cmp.Or(p.sideAgent, agent), o, now); err != nil {
			return err
		}
		return recordTurnMetadata(ctx, q, p, b, isNew, workID, o)
	})
}

func (s *Store) prepareTurnConversation(ctx context.Context, q *sqldb.Queries, p *Pending, b Binding, now int64, isNew bool, o Options) error {
	activity, err := q.NextActivity(ctx)
	if err != nil {
		return err
	}
	if isNew {
		err = q.InsertConversation(ctx, sqldb.InsertConversationParams{
			ID: p.ID, Workspace: b.Workspace, Endpoint: b.Endpoint, Upstream: b.Upstream, Model: b.Model,
			CreatedAt: now, UpdatedAt: now, Activity: activity, HandoffOf: nullString(p.HandoffOf),
		})
	} else {
		err = s.prepareContinuation(ctx, q, p, b, now, activity, o)
	}
	if err == nil && p.HandoffOf != "" {
		err = s.prepareHandoff(ctx, q, p, b, o, now)
	}
	return err
}

func recordTurnMetadata(ctx context.Context, q *sqldb.Queries, p *Pending, b Binding, isNew bool, workID string, o Options) error {
	if o.ContinuationReport != "" {
		n, err := q.StartAssistantContinuation(ctx, sqldb.StartAssistantContinuationParams{
			Report: o.ContinuationReport, NewRun: nullString(p.RunID), Previous: p.FollowsRunID,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return refuse(ErrStaleRevision)
		}
	}
	if err := saveConversationSettings(ctx, q, p, isNew, o); err != nil {
		return err
	}
	if err := bindProjectChat(ctx, q, o.ProjectChatWorkID, p.ID); err != nil {
		return err
	}
	if !isNew || o.ModelChoice != nil || o.Effort != "" || o.ContextWindow > 0 {
		target := ModelTarget{Upstream: b.Upstream, Model: b.Model, Effort: o.Effort}
		if err := recordModelTarget(ctx, q, p.RunID, target, o.ContextWindow, o.ModelChoice, o.ExpectedRunID); err != nil {
			return err
		}
	}
	if o.ProjectSessionReplyTo != "" {
		n, err := q.InsertProjectSessionReply(ctx, sqldb.InsertProjectSessionReplyParams{RunID: p.RunID, SessionRunID: o.ProjectSessionReplyTo})
		if err != nil {
			return err
		}
		if n == 0 {
			return refuse(ErrProjectSessionAlreadyReported)
		}
	}
	if workID == "" {
		return nil
	}
	return q.LinkAssistantWork(ctx, sqldb.LinkAssistantWorkParams{
		RunID: nullString(p.RunID), ConversationID: nullString(p.ID), ID: workID,
	})
}

func (p *Pending) ContextPrefix() string {
	if p.assistantContext != "" {
		return p.assistantContext
	}
	return p.Snapshot
}

func (p *Pending) checkContext(ctx context.Context, q *sqldb.Queries, o Options) error {
	if p.SideKind == SideFollowUp && p.FollowsRunID == "" {
		var err error
		if p.Snapshot, err = buildSnapshot(ctx, q, p.sideConv, p.SideOf); err != nil {
			return refuseRunError(err)
		}
	}
	if o.Check == nil {
		return nil
	}
	if err := o.Check(p.Prior, p.ContextPrefix()); err != nil {
		if p.HandoffOf != "" {
			err = &HandoffError{Sizes: p.handoff, Err: err}
		}
		return refuse(err)
	}
	return nil
}

func (s *Store) insertRun(ctx context.Context, q *sqldb.Queries, p *Pending, workspace, prompt, agent string, o Options, now int64) error {
	runSeq, err := q.NextRunSeq(ctx, p.ID)
	if err != nil {
		return err
	}
	if err = q.InsertRun(ctx, sqldb.InsertRunParams{ID: p.RunID, ConversationID: p.ID, Seq: runSeq, StartedAt: now}); err != nil {
		return err
	}
	msgSeq, err := insertMessage(ctx, q, p, "user", prompt, now)
	if err != nil {
		return err
	}
	if err = insertAttachments(ctx, q, p.RunID, o.Attachments); err != nil {
		return err
	}
	if err = s.insertWork(ctx, q, p, workspace, agent, msgSeq, o, now); err != nil || p.Snapshot == "" {
		return err
	}
	return q.InsertSnapshot(ctx, sqldb.InsertSnapshotParams{RunID: p.RunID, Content: p.Snapshot})
}

func (s *Store) prepareContinuation(ctx context.Context, q *sqldb.Queries, p *Pending, b Binding, now, activity int64, o Options) error {
	latest, err := q.LatestRun(ctx, p.ID)
	if err != nil {
		return err
	}
	if len(latest) == 1 {
		p.FollowsRunID = latest[0]
	}
	if o.ExpectedRunID != "" && p.FollowsRunID != o.ExpectedRunID {
		current, revisionErr := q.ProjectChatRevisionCurrent(ctx, sqldb.ProjectChatRevisionCurrentParams{
			WorkID: o.ProjectTurnWorkID, ExpectedRunID: o.ExpectedRunID,
		})
		if revisionErr != nil {
			return revisionErr
		}
		if !current {
			return refuse(ErrStaleRevision)
		}
	}
	c, err := q.LatestConversationTarget(ctx, p.ID)
	if err != nil {
		return err
	}
	if c.Workspace != b.Workspace || c.Endpoint != b.Endpoint || !continuationMatches(c, b, o) {
		return refuse(fmt.Errorf("history: %w", ErrMismatch))
	}
	if p.Recovered, err = s.recoverDead(ctx, q, p.ID, now); err != nil {
		return err
	}
	if p.Prior, err = turns(ctx, q, p.ID); err != nil {
		return refuseRunError(err)
	}
	if p.Unknown, err = unknownOperations(ctx, q, p.ID); err != nil {
		return err
	}
	if err = p.continueSideChat(ctx, q); err != nil {
		return err
	}
	return q.TouchConversation(ctx, sqldb.TouchConversationParams{UpdatedAt: now, Activity: activity, ID: p.ID})
}

// Check inherited fields under the conversation lock. A concurrent turn
// may have changed them since the caller resolved its target.
func continuationMatches(c sqldb.LatestConversationTargetRow, b Binding, o Options) bool {
	if o.ModelChoice == nil {
		return c.Upstream == b.Upstream && c.Model == b.Model
	}
	choice := o.ModelChoice
	return (choice.Upstream == b.Upstream || choice.Upstream == "" && c.Upstream == b.Upstream) &&
		(choice.Model == b.Model || choice.Model == "" && c.Model == b.Model) &&
		(choice.Effort != "" || c.Effort == o.Effort)
}

func (s *Store) recoverDead(ctx context.Context, q *sqldb.Queries, conv string, now int64) ([]Recovery, error) {
	undecided, err := q.UndecidedRuns(ctx)
	if err != nil {
		return nil, err
	}
	var out []Recovery
	for _, r := range undecided {
		if r.ConversationID != conv {
			continue
		}
		rec, decided, err := s.recoverRun(ctx, q, r.ID, now)
		if err != nil {
			return nil, refuseRunError(err)
		}
		if decided {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (p *Pending) Finish(ctx context.Context, answer, outcome string) error {
	return p.FinishNotice(ctx, answer, outcome, "")
}

func (p *Pending) FinishNotice(ctx context.Context, answer, outcome, failure string) error {
	return p.FinishTranscript(ctx, answer, outcome, failure, "", nil)
}

func (p *Pending) FinishTranscript(ctx context.Context, answer, outcome, failure, finalReply string, ends []int) error {
	if !outcomes[outcome] {
		return fmt.Errorf("history: unknown outcome: %w", ErrInvalid)
	}
	if err := p.writable(); err != nil {
		return err
	}
	err := p.s.writeTx(ctx, "record outcome", func(q *sqldb.Queries, now int64) error {
		n, err := q.FinishRun(ctx, sqldb.FinishRunParams{
			Outcome: sql.NullString{String: outcome, Valid: true}, FinishedAt: sql.NullInt64{Int64: now, Valid: true}, ID: p.RunID,
		})
		if err == nil && n != 1 {
			err = errors.New("run missing or finished")
		}
		if err == nil {
			err = q.SetWorkState(ctx, sqldb.SetWorkStateParams{State: outcome, RunID: p.RunID})
		}
		if err == nil {
			err = q.InsertNotice(ctx, sqldb.InsertNoticeParams{
				Outcome: outcome, Summary: noticeSummary(outcome, answer, failure), Now: now, ChildRunID: p.RunID,
			})
		}
		if err == nil {
			err = saveRunFailure(ctx, q, p.RunID, outcome, failure)
		}
		if err == nil && answer != "" {
			_, err = insertMessage(ctx, q, p, "assistant", answer, now)
		}
		if err == nil && len(ends) > 0 {
			data, _ := json.Marshal(ends)
			err = q.SaveCommentary(ctx, sqldb.SaveCommentaryParams{RunID: p.RunID, CommentaryEnds: sql.NullString{String: string(data), Valid: true}})
		}
		if err == nil && outcome == "completed" {
			err = p.saveAssistantOutcome(ctx, q, finalReply)
		}
		if err != nil {
			return err
		}
		activity, err := q.NextActivity(ctx)
		if err != nil {
			return err
		}
		return q.TouchConversation(ctx, sqldb.TouchConversationParams{UpdatedAt: now, Activity: activity, ID: p.ID})
	})
	if err != nil {
		return err
	}
	p.finished = true
	return nil
}

func (p *Pending) saveAssistantOutcome(ctx context.Context, q *sqldb.Queries, finalReply string) error {
	if p.Continuation != nil {
		return q.ScheduleAssistantContinuation(ctx, *p.Continuation)
	}
	if finalReply != "" {
		return q.SaveAssistantFinalReply(ctx, sqldb.SaveAssistantFinalReplyParams{RunID: p.RunID, ReplyText: finalReply})
	}
	return nil
}

func (p *Pending) Close() error {
	if p.lock == nil {
		return nil
	}
	err := p.lock.Close()
	p.lock = nil
	if err != nil {
		return fmt.Errorf("history: release conversation lock: %w", ErrStorage)
	}
	return nil
}

func (p *Pending) writable() error {
	switch {
	case p.finished:
		return fmt.Errorf("history: turn already finished: %w", ErrInvalid)
	case p.lock == nil:
		return fmt.Errorf("history: turn already closed: %w", ErrInvalid)
	}
	return nil
}

func insertMessage(ctx context.Context, q *sqldb.Queries, p *Pending, role, content string, now int64) (int64, error) {
	seq, err := q.NextMessageSeq(ctx, p.ID)
	if err != nil {
		return 0, err
	}
	return seq, q.InsertMessage(ctx, sqldb.InsertMessageParams{ConversationID: p.ID, Seq: seq, RunID: p.RunID, Role: role, Content: content, CreatedAt: now})
}

func (s *Store) resolve(ctx context.Context, workspace, id string) (string, error) {
	if workspace == "" {
		return "", fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	id = strings.ToLower(id)
	if len(id) < minPrefix || len(id) > idLen || strings.Trim(id, "0123456789abcdef") != "" {
		return "", fmt.Errorf("history: %w", ErrNotFound)
	}
	ids, err := s.q.FindConversation(ctx, sqldb.FindConversationParams{Workspace: workspace, Low: id, High: id + "g"})
	if err != nil {
		return "", storageError("find conversation", err)
	}
	switch len(ids) {
	case 0:
		return "", fmt.Errorf("history: %w", ErrNotFound)
	case 1:
		return ids[0], nil
	}
	return "", fmt.Errorf("history: %w", ErrAmbiguous)
}

func saveRunFailure(ctx context.Context, q *sqldb.Queries, run, outcome, failure string) error {
	if outcome == "completed" || failure == "" {
		return nil
	}
	return q.InsertRunFailure(ctx, sqldb.InsertRunFailureParams{RunID: run, Message: capNotice(failure)})
}

func turnOutcome(o, disposition sql.NullString) string {
	switch {
	case o.Valid:
		return o.String
	case disposition.Valid:
		return disposition.String
	}
	return OutcomeUnfinished
}

func randomID() string {
	b := make([]byte, idLen/2)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func storageError(op string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("history: %s: %w", op, err)
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() & 0xff {
		case 5, 6: // SQLITE_BUSY, SQLITE_LOCKED
			return fmt.Errorf("history: %s: %w", op, ErrBusy)
		case 11, 26: // SQLITE_CORRUPT, SQLITE_NOTADB
			return fmt.Errorf("history: %s: %w", op, ErrUnreadable)
		case 13: // SQLITE_FULL
			return fmt.Errorf("history: %s: disk is full: %w", op, ErrStorage)
		case 3, 8, 14: // SQLITE_PERM, SQLITE_READONLY, SQLITE_CANTOPEN
			return fmt.Errorf("history: %s: check permissions of the data directory: %w", op, ErrStorage)
		}
	}
	return fmt.Errorf("history: %s: %w", op, ErrStorage)
}

func openCreate(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDWR|os.O_CREATE, 0o600)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = root.OpenFile(name, os.O_RDWR, 0)
	}
	return f, err
}

func fsError(msg string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		msg += " (permission denied)"
	}
	return fmt.Errorf("history: %s: %w", msg, ErrStorage)
}
