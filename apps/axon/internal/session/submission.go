package session

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
)

// Existing entry IDs are also handles in collapse and compaction records.
// Fill only absent IDs; the offset counts all complete lines, even malformed ones.
func (e *Entry) ensureID(sessionID string, off int64) {
	if e.ID == "" {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", sessionID, off)))
		e.ID = fmt.Sprintf("legacy-%x", sum[:16])
	}
}

// ErrSubmissionPending means another accepted input owns the key but has no durable ID yet.
var ErrSubmissionPending = errors.New("submission pending")

// Submission reserves one input until Commit or Cancel. Do not copy it.
type Submission struct {
	l    *Log
	key  string
	done bool
}

// ReserveSubmission atomically checks for a committed duplicate and reserves a new input.
// A duplicate returns nil and its durable ID; an empty key disables deduplication.
func (l *Log) ReserveSubmission(key string) (reservation *Submission, existingID string, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.writeErr != nil {
		return nil, "", l.writeErr
	}
	if !utf8.ValidString(key) {
		return nil, "", errors.New("invalid UTF-8 submission key")
	}
	if id := l.keys[key]; id != "" {
		return nil, id, nil
	}
	if l.pending[key] != nil {
		return nil, "", ErrSubmissionPending
	}
	r := &Submission{l: l, key: key}
	if key != "" {
		if l.pending == nil {
			l.pending = make(map[string]*Submission)
		}
		l.pending[key] = r
	}
	return r, "", nil
}

// Cancel releases an undelivered reservation. It is safe after Commit.
func (r *Submission) Cancel() {
	r.l.mu.Lock()
	defer r.l.mu.Unlock()
	r.release()
}

func (r *Submission) release() {
	if r.done {
		return
	}
	if r.l.pending[r.key] == r {
		delete(r.l.pending, r.key)
	}
	r.done = true
}

// Commit consumes the reservation, even on failure. Only a nil error confirms durability.
func (r *Submission) Commit(e Entry) (id string, offset int64, err error) { //nolint:gocognit // ordered state machine/dispatch shares local state; splitting would obscure control flow
	l := r.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if r.done || (r.key != "" && l.pending[r.key] != r) {
		return "", 0, errors.New("inactive submission")
	}
	defer r.release()
	if l.writeErr != nil {
		return "", 0, l.writeErr
	}
	if err := checkSubmission(&e); err != nil {
		return "", 0, err
	}
	e.IdempotencyKey = r.key
	line, err := encodeEntry(&e)
	if err != nil {
		return "", 0, err
	}
	// Put can reuse an existing file, including one created by an old writer.
	// Sync dependencies before even writing a recoverable, keyed log record.
	hasBlob := false
	var blocks []core.Block
	if e.Message != nil {
		blocks = e.Message.Blocks
	}
	for _, b := range blocks {
		if b.Blob == "" {
			continue
		}
		if !filepath.IsLocal(b.Blob) || filepath.Base(b.Blob) != b.Blob || b.Blob == "." {
			return "", 0, errors.New("invalid submission blob name")
		}
		if err := l.syncPath(l.blobs.Path(b.Blob)); err != nil {
			return "", 0, err
		}
		hasBlob = true
	}
	if hasBlob {
		for _, dir := range []string{l.blobs.dir, filepath.Dir(l.blobs.dir)} {
			if err := l.syncPath(dir); err != nil {
				return "", 0, err
			}
		}
	}
	if err := l.appendLocked(e, line, true); err != nil {
		return "", 0, err
	}
	return e.ID, l.size - int64(len(line)), nil
}

// checkSubmission accepts a user message, or a client entry whose model
// content, if any, is a user message.
func checkSubmission(e *Entry) error {
	switch e.Kind {
	case KindMessage:
		if e.Message == nil || e.Message.Role != core.RoleUser {
			return errors.New("submission requires a user message")
		}
	case KindClient:
		if e.ClientKind == "" || !utf8.ValidString(e.ClientKind) {
			return errors.New("client entry requires a kind")
		}
		if e.Message != nil && e.Message.Role != core.RoleUser {
			return errors.New("client entry content must be a user message")
		}
	default:
		return errors.New("submission requires a user message or client entry")
	}
	return nil
}

// Interrupted reports an unfinished reply detected at Open that the user had
// not aborted, not a live operation. Messages already includes error results
// for calls without a durable answer, except for those Replays returns.
func (l *Log) Interrupted() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.interrupted
}

func (l *Log) syncPath(path string) error {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return err
	}
	err = l.syncFile(f)
	cerr := f.Close()
	if err != nil {
		return err
	}
	return cerr
}

// syncDirs syncs dir and every ancestor up to l.top, the storage root. Any
// of them may have been created by MkdirAll here or by another writer, and an
// existing directory says nothing about whether its entry is durable. The
// root's own entry belongs to whoever provisioned it, so nothing above is
// synced.
func (l *Log) syncDirs(dir string) error {
	for {
		if err := l.syncPath(dir); err != nil {
			return err
		}
		parent := filepath.Dir(dir)
		if dir == l.top || parent == dir {
			return nil
		}
		dir = parent
	}
}
