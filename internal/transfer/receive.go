package transfer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cheetahbyte/project-callosum/internal/localtools"
)

const (
	// maxPending bounds the unfinished transfers of one owner.
	maxPending = 8

	// stagePrefix names the private staging directories. They are inside the
	// root because publishing by rename needs the same filesystem.
	stagePrefix = ".callosum-transfer-"
	archiveName = "archive"
)

var (
	errUnknownTransfer = errors.New("transfer: unknown transfer")
	errDisconnected    = errors.New("transfer: the sender disconnected")
	errExists          = errors.New("transfer: the destination already exists")
	errUnsafeArchive   = errors.New("transfer: the archive has an unsafe or inconsistent entry")
	errTooLarge        = errors.New("transfer: the content exceeds the size limit")
)

type limits struct {
	bytes   int64
	entries int
}

// Receiver accepts transfers into one directory. It is safe for concurrent
// use. A destination appears in one step, complete and verified, and never
// replaces anything. Publishing takes the localtools writer slot of the
// directory and fails with localtools.ErrBusy if another writer holds it, so
// callers must not hold the slot themselves.
type Receiver struct {
	path   string
	root   *os.Root
	limits limits

	publishing sync.Mutex

	mu      sync.Mutex
	closed  bool
	pending map[pendingKey]*incoming
}

type pendingKey struct{ owner, id string }

// incoming is one unfinished transfer. Its mutex is never held while taking
// the Receiver's.
type incoming struct {
	destination string
	stageName   string // relative to the Receiver's root
	gone        atomic.Bool

	mu      sync.Mutex
	done    bool
	stage   *os.Root
	archive *os.File
	size    int64
	digest  hash.Hash
}

// NewReceiver receives into root, an existing directory given as an absolute
// path. Destinations cannot leave it, not even through symbolic links.
func NewReceiver(root string) (*Receiver, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("transfer: the root must be an absolute path")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, fmt.Errorf("transfer: open root: %w", err)
	}
	return &Receiver{
		path:    root,
		root:    dir,
		limits:  limits{bytes: maxBytes, entries: maxEntries},
		pending: map[pendingKey]*incoming{},
	}, nil
}

// Handle performs one request from Send. owner identifies the authenticated
// connection it arrived on; transfers of other owners are out of reach. Errors
// do not contain paths of this computer.
func (r *Receiver) Handle(ctx context.Context, owner string, raw json.RawMessage) (json.RawMessage, error) {
	var req request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, errors.New("transfer: malformed request")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("transfer: malformed request")
	}
	if err := ctx.Err(); err != nil && req.Action != actionCommit && req.Action != actionAbort {
		return nil, err
	}
	key := pendingKey{owner, req.Transfer}
	res := response{Transfer: req.Transfer}
	var err error
	switch req.Action {
	case actionBegin:
		err = r.begin(key, req.Destination)
	case actionChunk:
		res.Size, err = r.chunk(key, req.Offset, req.Data)
	case actionCommit:
		res.Size, res.Digest = req.Size, req.Digest
		err = r.commit(ctx, key, req)
	case actionAbort:
		err = r.abort(key)
	default:
		err = errors.New("transfer: unknown action")
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// Disconnect discards the unfinished transfers of owner and waits for its
// requests that are still running. Published content stays.
func (r *Receiver) Disconnect(owner string) {
	r.discardAll(func(k pendingKey) bool { return k.owner == owner })
}

// Close discards all unfinished transfers and releases the root directory.
func (r *Receiver) Close() error {
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.discardAll(func(pendingKey) bool { return true })
	return r.root.Close()
}

func (r *Receiver) discardAll(match func(pendingKey) bool) {
	var found []*incoming
	r.mu.Lock()
	for key, in := range r.pending {
		if match(key) {
			in.gone.Store(true) // interrupts a running commit
			delete(r.pending, key)
			found = append(found, in)
		}
	}
	r.mu.Unlock()
	for _, in := range found {
		in.mu.Lock()
		r.discard(in)
		in.mu.Unlock()
	}
}

// discard removes the staged content. The caller holds in.mu.
func (r *Receiver) discard(in *incoming) {
	if in.done {
		return
	}
	in.done = true
	// Best effort: the staging directory is private and never reused.
	_ = in.archive.Close()
	_ = in.stage.Close()
	_ = r.root.RemoveAll(in.stageName)
}

func (r *Receiver) begin(key pendingKey, destination string) error {
	if id, err := hex.DecodeString(key.id); err != nil || len(id) != 16 || hex.EncodeToString(id) != key.id {
		return errors.New("transfer: invalid transfer ID")
	}
	if !validDestination(destination) {
		return errors.New("transfer: the destination must be a clean relative path")
	}
	// Refuse a taken destination before any content is sent. commit decides.
	if _, err := r.root.Lstat(destination); err == nil {
		return errExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("transfer: check destination: %w", withoutPath(err))
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errors.New("transfer: the receiver is closed")
	}
	if r.pending[key] != nil {
		return errors.New("transfer: transfer ID already in use")
	}
	count := 0
	for other := range r.pending {
		if other.owner == key.owner {
			count++
		}
	}
	if count >= maxPending {
		return errors.New("transfer: too many unfinished transfers")
	}
	in, err := r.openStage()
	if err != nil {
		return fmt.Errorf("transfer: prepare staging: %w", withoutPath(err))
	}
	in.destination = destination
	r.pending[key] = in
	return nil
}

func (r *Receiver) openStage() (*incoming, error) {
	in := &incoming{stageName: stagePrefix + newID(), digest: sha256.New()}
	if err := r.root.Mkdir(in.stageName, 0o700); err != nil {
		return nil, err
	}
	var err error
	if in.stage, err = r.root.OpenRoot(in.stageName); err == nil {
		if in.archive, err = in.stage.OpenFile(archiveName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			return in, nil
		}
		_ = in.stage.Close() // the error above is the one to report
	}
	_ = r.root.RemoveAll(in.stageName) // likewise
	return nil, err
}

// take returns the unfinished transfer with its mutex held.
func (r *Receiver) take(key pendingKey) (*incoming, error) {
	r.mu.Lock()
	in := r.pending[key]
	r.mu.Unlock()
	if in == nil {
		return nil, errUnknownTransfer
	}
	in.mu.Lock()
	if in.done {
		in.mu.Unlock()
		return nil, errUnknownTransfer
	}
	return in, nil
}

// finish discards a transfer obtained from take and forgets it.
func (r *Receiver) finish(key pendingKey, in *incoming) {
	r.discard(in)
	in.mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	// After a disconnect the same key may already name another transfer.
	if r.pending[key] == in {
		delete(r.pending, key)
	}
}

func (r *Receiver) abort(key pendingKey) error {
	in, err := r.take(key)
	if err != nil {
		return err
	}
	r.finish(key, in)
	return nil
}

func (r *Receiver) chunk(key pendingKey, offset int64, data []byte) (int64, error) {
	in, err := r.take(key)
	if err != nil {
		return 0, err
	}
	defer in.mu.Unlock()
	switch {
	case len(data) == 0 || len(data) > chunkBytes:
		return 0, errors.New("transfer: invalid chunk size")
	case offset != in.size:
		return 0, errors.New("transfer: chunk out of order")
	case int64(len(data)) > r.limits.bytes-in.size:
		return 0, errTooLarge
	}
	// A failed write is overwritten or discarded: size only counts whole chunks.
	if _, err = in.archive.WriteAt(data, offset); err != nil {
		return 0, fmt.Errorf("transfer: store chunk: %w", withoutPath(err))
	}
	_, _ = in.digest.Write(data) // a hash never returns an error
	in.size += int64(len(data))
	return in.size, nil
}

// commit verifies, unpacks and publishes a transfer. It ends the transfer
// whatever the result.
func (r *Receiver) commit(ctx context.Context, key pendingKey, req request) error {
	in, err := r.take(key)
	if err != nil {
		return err
	}
	defer r.finish(key, in)
	if req.Size != in.size || req.Digest != hex.EncodeToString(in.digest.Sum(nil)) {
		return errors.New("transfer: the content is incomplete or damaged")
	}
	check := func() error {
		if in.gone.Load() {
			return errDisconnected
		}
		return ctx.Err()
	}
	if err = r.unpack(in, check); err != nil {
		return err
	}
	return r.publish(in, check)
}

// unpack writes the archive's single top-level file or directory to topName
// in the staging directory.
func (r *Receiver) unpack(in *incoming, check func() error) error {
	archive, err := zip.NewReader(in.archive, in.size)
	if err != nil {
		return errors.New("transfer: not a valid archive")
	}
	if len(archive.File) > r.limits.entries {
		return errors.New("transfer: the content has too many entries")
	}
	u := unpacker{stage: in.stage, check: check, left: r.limits.bytes, dirs: map[string]bool{}}
	for _, f := range archive.File {
		if err = check(); err != nil {
			return err
		}
		if err = u.add(f); err != nil {
			return err
		}
	}
	return u.addLinks()
}

type unpacker struct {
	stage *os.Root
	check func() error
	left  int64           // bytes that may still be written
	dirs  map[string]bool // directories created so far
	links []stagedLink
}

type stagedLink struct{ name, target string }

// add unpacks one entry. A parent must be a directory from an earlier entry,
// so nothing is ever written through a symbolic link.
func (u *unpacker) add(f *zip.File) error {
	name, isDir := strings.CutSuffix(f.Name, "/")
	mode := f.Mode()
	if !fs.ValidPath(name) || !filepath.IsLocal(name) ||
		(name != topName && !u.dirs[path.Dir(name)]) ||
		mode.IsDir() != isDir ||
		mode&^(fs.ModeDir|fs.ModeSymlink|fs.ModePerm) != 0 {
		return errUnsafeArchive
	}
	switch {
	case isDir:
		if err := u.stage.Mkdir(name, 0o700); err != nil {
			return unpackError(err)
		}
		u.dirs[name] = true
		return nil
	case mode.Type() == fs.ModeSymlink:
		var target strings.Builder
		if f.UncompressedSize64 == 0 || f.UncompressedSize64 > maxLinkBytes || name == topName {
			return errUnsafeArchive
		}
		if err := u.copy(&target, f); err != nil {
			return err
		}
		u.links = append(u.links, stagedLink{name, target.String()})
		return nil
	default:
		perm := fs.FileMode(0o600)
		if mode&0o100 != 0 {
			perm = 0o700
		}
		out, err := u.stage.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return unpackError(err)
		}
		err = u.copy(out, f)
		if closeErr := out.Close(); err == nil && closeErr != nil {
			err = unpackError(closeErr)
		}
		return err
	}
}

// copy expands f without trusting the size it declares.
func (u *unpacker) copy(w io.Writer, f *zip.File) error {
	if f.UncompressedSize64 > uint64(u.left) { //nolint:gosec // G115: left never drops below zero.
		return errTooLarge
	}
	size := int64(f.UncompressedSize64) //nolint:gosec // G115: at most left, which is an int64.
	in, err := f.Open()
	if err != nil {
		return unpackError(err)
	}
	defer func() { _ = in.Close() }() // only read from
	n, err := io.Copy(w, checkedReader{u.check, io.LimitReader(in, size+1)})
	if err != nil {
		return unpackError(err)
	}
	if n != size {
		return errUnsafeArchive
	}
	u.left -= size
	return nil
}

// addLinks creates the symbolic links after everything else, then requires
// each to lead to something inside the received directory.
func (u *unpacker) addLinks() error {
	if len(u.links) == 0 {
		return nil
	}
	for _, l := range u.links {
		if err := u.stage.Symlink(l.target, l.name); err != nil {
			return unpackError(err)
		}
	}
	top, err := u.stage.OpenRoot(topName)
	if err != nil {
		return unpackError(err)
	}
	defer func() { _ = top.Close() }() // only read from
	for _, l := range u.links {
		if err = u.check(); err != nil {
			return err
		}
		if !linkStaysInside(top, strings.TrimPrefix(l.name, topName+"/")) {
			return errUnsafeArchive
		}
	}
	return nil
}

func unpackError(err error) error {
	return fmt.Errorf("transfer: unpack: %w", withoutPath(err))
}

// publish moves the unpacked content to its destination in one exclusive
// rename, while holding the workspace's writer slot like any other edit.
func (r *Receiver) publish(in *incoming, check func() error) (err error) {
	if _, err = in.stage.Lstat(topName); err != nil {
		return errUnsafeArchive // an empty archive
	}
	// Transfers of this Receiver take turns instead of finding each other busy.
	r.publishing.Lock()
	defer r.publishing.Unlock()
	slot, err := localtools.OpenWritable(r.path)
	if errors.Is(err, localtools.ErrBusy) {
		return fmt.Errorf("transfer: %w", localtools.ErrBusy)
	}
	if err != nil {
		return fmt.Errorf("transfer: take the writer slot: %w", withoutPath(err))
	}
	defer func() { _ = slot.Close() }() // only its lock was used
	// The slot is taken by path: make sure it is the directory written to.
	locked, err := os.Stat(r.path)
	if err != nil {
		return fmt.Errorf("transfer: check root: %w", withoutPath(err))
	}
	if own, statErr := r.root.Stat("."); statErr != nil || !os.SameFile(locked, own) {
		return errors.New("transfer: the root directory was replaced")
	}
	// The last chance to cancel: from here on the content gets published.
	if err = check(); err != nil {
		return err
	}

	parent, name := path.Split(in.destination)
	parent = path.Clean(parent)
	if err = r.root.MkdirAll(parent, 0o750); err != nil {
		return fmt.Errorf("transfer: create parent directory: %w", withoutPath(err))
	}
	from, err := in.stage.Open(".")
	if err != nil {
		return fmt.Errorf("transfer: publish: %w", withoutPath(err))
	}
	defer func() { _ = from.Close() }() // only read from
	to, err := r.root.Open(parent)
	if err != nil {
		return fmt.Errorf("transfer: publish: %w", withoutPath(err))
	}
	defer func() { _ = to.Close() }() // only read from
	err = renameNew(int(from.Fd()), topName, int(to.Fd()), name)
	if errors.Is(err, fs.ErrExist) {
		return errExists
	}
	if err != nil {
		return fmt.Errorf("transfer: publish: %w", withoutPath(err))
	}
	return nil
}
