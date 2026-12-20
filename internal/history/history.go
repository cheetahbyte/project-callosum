// Package history keeps durable conversations in a private local SQLite
// database. A turn is accepted (conversation, run and user message committed
// together) before any model request and finished with one atomic terminal
// record. An OS advisory lock, released when its file closes or the process
// dies, keeps one turn per conversation in flight; no transaction is held
// across inference.
//
// Every error wraps one of the exported sentinels and never includes SQL,
// parameters, message text or driver output.
package history

//go:generate sqlc generate -f ../../sqlc.yaml

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Errors returned by this package. Callers match them with errors.Is.
var (
	ErrInvalid     = errors.New("invalid history request")
	ErrNotFound    = errors.New("no conversation with that ID in this working directory")
	ErrAmbiguous   = errors.New("conversation ID prefix matches more than one conversation; use more characters")
	ErrMismatch    = errors.New("conversation was started with a different endpoint, upstream or model; switching is not supported")
	ErrConflict    = errors.New("conversation is in use by another callosum process; wait for it to finish and retry")
	ErrBusy        = errors.New("history storage is busy; retry shortly")
	ErrUnreadable  = errors.New("history database is unreadable or not a Callosum database; it was left unchanged")
	ErrUnsupported = errors.New("history database was written by a newer callosum; upgrade callosum to read it")
	ErrStorage     = errors.New("history storage failed")
)

// OutcomeUnfinished marks a turn that was accepted but has no terminal
// record: it is still running, or its process ended before finishing.
const OutcomeUnfinished = "unfinished"

const (
	dbName    = "history.db"
	appID     = 0x43414c4f // "CALO"
	idLen     = 32
	minPrefix = 4
	openWait  = 10 * time.Second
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

// Binding fixes what a conversation runs against. It is set by the first
// turn and must match on every continuation.
type Binding struct {
	Workspace, Endpoint, Upstream, Model string
}

// Summary describes one conversation in a list.
type Summary struct {
	ID    string
	State string // outcome of the latest turn, or OutcomeUnfinished
	// Updated is the last accepted or finished turn.
	Updated time.Time
}

// Turn is one user prompt with its answer and terminal outcome.
type Turn struct {
	Prompt, Answer string
	Outcome        string // a Finish outcome, or OutcomeUnfinished
}

// Store is an open history database. It is safe for concurrent use.
type Store struct {
	root  *os.Root
	db    *sql.DB
	q     *sqldb.Queries
	now   func() time.Time
	newID func() string

	closeOnce sync.Once
	closeErr  error
}

// Pending is an accepted turn. Its lock is held until Close.
type Pending struct {
	ID, RunID string
	Prior     []Turn // earlier turns of the conversation, in order

	s        *Store
	lock     *os.File
	finished bool
}

// Open creates dir (0700) and the database (0600) if needed and applies
// pending migrations. Concurrent opens are serialized by an OS lock.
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
	// The data directory is chosen by the caller, never by a repository.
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
	lock, err := lockWait(ctx, root, "open.lock")
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }() // releasing the lock cannot lose data

	f, err := openCreate(root, dbName)
	if err != nil {
		return nil, fsError("cannot open the history database", err)
	}
	if err = f.Close(); err != nil {
		return nil, fsError("cannot open the history database", err)
	}
	path := filepath.Join(root.Name(), dbName)
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, storageError("open", err)
	}
	if err := migrate(ctx, db, migs); err != nil {
		_ = db.Close() // the migration error is the one to report
		return nil, err
	}
	return &Store{root: root, db: db, q: sqldb.New(db), now: time.Now, newID: randomID}, nil
}

func migrate(ctx context.Context, db *sql.DB, migs []string) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return storageError("open", err)
	}
	defer func() { _ = conn.Close() }() // returns the connection to the pool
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
	// Switch to WAL only once the file is known to be ours; it persists.
	if _, err := conn.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		return storageError("set journal mode", err)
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
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	// Re-check under the write lock so a racing writer cannot apply it twice.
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

// Close closes the database. Pending turns should be closed first. Later
// calls return the first result.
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

// List returns the conversations of workspace, most recent first.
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
		out[i] = Summary{ID: r.ID, State: outcome(r.Outcome), Updated: time.Unix(0, r.UpdatedAt)}
	}
	return out, nil
}

// Show returns the turns of a conversation in workspace. id may be a unique
// prefix of at least four characters.
func (s *Store) Show(ctx context.Context, workspace, id string) ([]Turn, error) {
	id, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return nil, err
	}
	return s.turns(ctx, s.q, id)
}

// Begin accepts a turn. A blank id starts a new conversation; otherwise id
// (or a unique prefix) names one in b.Workspace with the same binding.
func (s *Store) Begin(ctx context.Context, b Binding, id, prompt string) (*Pending, error) {
	if b.Workspace == "" || b.Endpoint == "" || b.Upstream == "" || b.Model == "" {
		return nil, fmt.Errorf("history: incomplete binding: %w", ErrInvalid)
	}
	if prompt == "" {
		return nil, fmt.Errorf("history: empty prompt: %w", ErrInvalid)
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("history: %w", err)
	}
	isNew := id == ""
	if isNew {
		id = s.newID()
	} else {
		var err error
		if id, err = s.resolve(ctx, b.Workspace, id); err != nil {
			return nil, err
		}
	}
	lock, err := lockTry(s.root, "turns/"+id+".lock")
	if err != nil {
		return nil, err
	}
	p := &Pending{ID: id, RunID: randomID(), s: s, lock: lock}
	if err := s.accept(ctx, p, b, isNew, prompt); err != nil {
		_ = lock.Close() // the acceptance error is the one to report
		return nil, err
	}
	return p, nil
}

func (s *Store) accept(ctx context.Context, p *Pending, b Binding, isNew bool, prompt string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storageError("accept turn", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	q := s.q.WithTx(tx)
	now := s.now().UnixNano()
	activity, err := q.NextActivity(ctx)
	if err != nil {
		return storageError("accept turn", err)
	}
	if isNew {
		err = q.InsertConversation(ctx, sqldb.InsertConversationParams{
			ID: p.ID, Workspace: b.Workspace, Endpoint: b.Endpoint, Upstream: b.Upstream, Model: b.Model,
			CreatedAt: now, UpdatedAt: now, Activity: activity,
		})
	} else {
		var c sqldb.Conversation
		if c, err = q.GetConversation(ctx, p.ID); err != nil {
			return storageError("accept turn", err)
		}
		if c.Workspace != b.Workspace || c.Endpoint != b.Endpoint || c.Upstream != b.Upstream || c.Model != b.Model {
			return fmt.Errorf("history: %w", ErrMismatch)
		}
		if p.Prior, err = s.turns(ctx, q, p.ID); err != nil {
			return err
		}
		err = q.TouchConversation(ctx, sqldb.TouchConversationParams{UpdatedAt: now, Activity: activity, ID: p.ID})
	}
	if err != nil {
		return storageError("accept turn", err)
	}
	runSeq, err := q.NextRunSeq(ctx, p.ID)
	if err == nil {
		err = q.InsertRun(ctx, sqldb.InsertRunParams{ID: p.RunID, ConversationID: p.ID, Seq: runSeq, StartedAt: now})
	}
	if err == nil {
		err = insertMessage(ctx, q, p, "user", prompt, now)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return storageError("accept turn", err)
	}
	return nil
}

// Finish records the terminal outcome and any answer text atomically.
// outcome is completed, incomplete, cancelled or failed; a non-empty answer
// with another outcome is partial text. Finish does not release the lock.
func (p *Pending) Finish(ctx context.Context, answer, outcome string) error {
	switch {
	case !outcomes[outcome]:
		return fmt.Errorf("history: unknown outcome: %w", ErrInvalid)
	case p.finished:
		return fmt.Errorf("history: turn already finished: %w", ErrInvalid)
	case p.lock == nil:
		return fmt.Errorf("history: turn already closed: %w", ErrInvalid)
	}
	s := p.s
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return storageError("record outcome", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	q := s.q.WithTx(tx)
	now := s.now().UnixNano()
	n, err := q.FinishRun(ctx, sqldb.FinishRunParams{
		Outcome: sql.NullString{String: outcome, Valid: true}, FinishedAt: sql.NullInt64{Int64: now, Valid: true}, ID: p.RunID,
	})
	if err == nil && n != 1 {
		err = errors.New("run missing or finished")
	}
	if err == nil && answer != "" {
		err = insertMessage(ctx, q, p, "assistant", answer, now)
	}
	var activity int64
	if err == nil {
		activity, err = q.NextActivity(ctx)
	}
	if err == nil {
		err = q.TouchConversation(ctx, sqldb.TouchConversationParams{UpdatedAt: now, Activity: activity, ID: p.ID})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return storageError("record outcome", err)
	}
	p.finished = true
	return nil
}

// Close releases the conversation lock. It is safe to call more than once.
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

func insertMessage(ctx context.Context, q *sqldb.Queries, p *Pending, role, content string, now int64) error {
	seq, err := q.NextMessageSeq(ctx, p.ID)
	if err != nil {
		return err
	}
	return q.InsertMessage(ctx, sqldb.InsertMessageParams{ConversationID: p.ID, Seq: seq, RunID: p.RunID, Role: role, Content: content, CreatedAt: now})
}

func (s *Store) turns(ctx context.Context, q *sqldb.Queries, id string) ([]Turn, error) {
	rows, err := q.ListTurns(ctx, id)
	if err != nil {
		return nil, storageError("read conversation", err)
	}
	out := make([]Turn, len(rows))
	for i, r := range rows {
		out[i] = Turn{Prompt: r.Prompt, Answer: r.Answer.String, Outcome: outcome(r.Outcome)}
	}
	return out, nil
}

// resolve maps a full ID or unique prefix to a conversation in workspace.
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

func outcome(o sql.NullString) string {
	if !o.Valid {
		return OutcomeUnfinished
	}
	return o.String
}

func randomID() string {
	b := make([]byte, idLen/2)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// storageError classifies err without exposing its text.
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

// openCreate opens or creates name in root. A racing creator can make
// Root.OpenFile with O_CREATE fail with ENOENT (seen on darwin, Go 1.27)
// although the file then exists, so retry once without O_CREATE.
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
