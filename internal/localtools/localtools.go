// Package localtools exposes one local Workspace directory to a model through
// Tools. Open offers read-only inspection ("list", "read", "find" and
// "grep"); OpenWritable also offers "write" and "edit".
//
//	ws, err := localtools.Open(dir)
//	defer ws.Close()
//	out, err := ws.Call(ctx, "read", json.RawMessage(`{"path":"go.mod"}`))
//
// Arguments are JSON objects; unknown fields are rejected. path is required
// and relative to the Workspace root ("." is the root). offset is zero-based:
// an entry index for list, a byte offset for read. Results are compact JSON
// and bounded to one page; next_offset is present only when more remains.
//
//	list(path, offset?): {"path","offset","total","entries":[{"name","type","size"?}],"next_offset"?}
//	      type is "file", "dir", "symlink" or "other"; size only for files.
//	read(path, offset?): {"path","offset","size","content","next_offset"?,"revision"?}
//	      content is UTF-8 text that never ends inside a character.
//	find(pattern, path?, offset?): {"path","pattern","offset","matches":[{"path","type"}],"next_offset"?,"incomplete"?}
//	grep(pattern, path?, glob?, offset?): {"path","pattern","offset","matches":[{"path","line","text"}],
//	      "files_scanned","files_skipped"?,"next_offset"?,"incomplete"?}
//
// find and grep search in-process from path (default "."), in lexical order,
// through the same root as read. They report symlinks without following
// them, do not descend into ignoredDirs below the start, and page matches by
// offset (SearchPageMatches at most). A find pattern with *, ? or [ is a
// glob over the base name, or the whole path if it contains a slash; other
// patterns match a case-insensitive substring of the path. grep's pattern is
// RE2 (linear time); glob filters files like a find pattern. It ignores
// files with NUL bytes, skips and counts files over MaxGrepFileBytes, and
// returns line excerpts of at most SearchLineBytes. Each call stops after a
// deadline or an entry or byte budget and then names it in incomplete.
//
// A writable Workspace adds revision to reads of files up to MaxFileBytes,
// and offers:
//
//	write(path, content, revision?): {"path","revision"}
//	edit(path, old, new, revision):  {"path","revision"}
//
// write without revision creates the file only if path is absent; with
// revision it replaces the file only if it still has that revision. edit
// replaces the one exact occurrence of old with new and requires a revision.
// A revision is opaque and only valid in the Workspace value that returned
// it, for the same cleaned path, while the content is unchanged; fabricated,
// stale or earlier-session revisions are refused without modifying the file.
// Mutation results report the cleaned, slash-separated path and the new
// revision, so mutations can be chained without rereading.
//
// Content is UTF-8 text without NUL bytes, at most MaxFileBytes. The parent
// directory must exist. Mutations never follow a symlink in the last path
// element, write a temporary file in the target directory, and publish it
// atomically: by hard link for creates (failing if the path exists) and by
// rename for replacements, which keeps the permission bits but not
// ownership, extended attributes or other hard links to the old file.
// Failures remove the temporary file and leave the target unchanged.
//
// Containment is enforced during access by os.Root, so paths that leave the
// root, including through symlinks, are refused. Only directories and regular
// files are opened, without blocking on FIFOs or devices. Errors are fixed,
// actionable messages that contain neither host paths nor tool arguments, so
// they are safe to return to the model and to log.
//
// A writable Workspace holds a non-blocking exclusive flock on the root
// directory until Close, so at most one Callosum writer, in any process, uses
// a directory at a time; the kernel releases it when the process exits, and
// no lock file is left behind; a second open fails with an error that wraps
// ErrBusy. Mutations within a Workspace are serialized.
// Close waits for a running mutation or command before releasing the slot.
// External writers (editors, git, shells) are not locked out: a revision
// check just before publishing narrows, but cannot close, the window in which
// their concurrent change is overwritten. Writes are only supported on Linux
// and macOS. Nothing outside explicit mutations is persisted.
//
// OpenNative also offers shell, which runs commands as the OS user. It is not
// a sandbox: a command can read, change or reach anything the user can,
// regardless of cwd or the Workspace.
//
//	shell(command, cwd?, timeout_seconds?): {"status","exit_code"?,"stdout","stderr","truncated"}
//
// command runs as /bin/sh -c in cwd (relative, default ".") with stdin from
// /dev/null and an environment of a fixed PATH, TERM=dumb and only HOME,
// USER, LOGNAME, TMPDIR and LANG from the host. timeout_seconds defaults to
// 30 and is at most 1800. status is "exited" (with exit_code; 128+n after
// signal n), "timeout", "cancelled" or "launch_failed". stdout and stderr
// are valid UTF-8; a stream too long for its share of MaxShellResultBytes
// keeps its start and its end around one "[... N bytes omitted ...]" line.
// truncated reports whether anything was dropped. On timeout, cancellation,
// Close, and after the shell exits, its process group is killed. The call
// returns once the shell is reaped and
// holds the writer slot until then. A stopped or failed command may already
// have changed state, and descendants that left the group may survive.
//
// A Workspace is safe for concurrent use.
package localtools

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"
)

const (
	// ListPageEntries is the maximum number of entries in one list result.
	ListPageEntries = 100
	// ReadPageBytes is the maximum number of content bytes in one read result.
	ReadPageBytes = 32 << 10
	// MaxFileBytes is the largest file a writable Workspace creates, replaces
	// or reports a revision for.
	MaxFileBytes = 1 << 20

	maxPathBytes = 4096
	maxArgsBytes = 16 << 20
)

// Workspace is an open Workspace root.
type Workspace struct {
	root *os.Root

	// Set only for writable Workspaces.
	key  []byte        // signs revisions issued by this Workspace
	lock *os.File      // lifetime writer slot; nil on an edit-only Workspace
	mu   chan struct{} // serializes mutations sharing a lifetime writer slot

	// Set only for native Workspaces.
	dir       string             // absolute root path, for command cwd
	shellExec string             // executable used to launch the shell
	shellArgs []string           // trusted launcher arguments before -c
	stop      context.Context    // cancelled by Close to stop commands
	cancel    context.CancelFunc // cancels stop
}

// Open opens the directory at path as a read-only Workspace root.
func Open(path string) (*Workspace, error) {
	if path == "" {
		return nil, errors.New("open workspace: empty path")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, fmt.Errorf("open workspace: %w", err)
	}
	return &Workspace{root: root}, nil
}

// ErrBusy reports that another writable Workspace, in this or another
// process, holds the writer slot of the directory.
var ErrBusy = errors.New("another Callosum writer is using this workspace; wait for it to finish")

// ErrMoved reports that the path no longer names the directory that was
// opened, so its writer slot protects nothing at that path.
var ErrMoved = errors.New("the workspace was moved or replaced")

// OpenWritable opens the directory at path as a Workspace root that also
// offers write and edit. It fails with an error wrapping ErrBusy if another
// writable Workspace, in this or another process, has the directory open.
func OpenWritable(path string) (*Workspace, error) {
	w, err := Open(path)
	if err != nil {
		return nil, err
	}
	dir, err := w.takeWriter()
	if err != nil {
		_ = w.root.Close() // best effort: the open or lock error is the one to report
		return nil, fmt.Errorf("open workspace: %w", err)
	}
	w.enableEdits()
	w.lock = dir
	w.mu = make(chan struct{}, 1)
	return w, nil
}

// SupportsEdit reports whether the platform can enforce the Workspace writer slot.
// The OS still decides whether any given edit can write to its target.
func SupportsEdit() bool { return writerSupported }

// OpenEditable opens a pinned root for read and revision-checked edit. It
// takes the same writer slot as OpenWritable, but only for the duration of
// each edit, so serving reads does not exclude other Callosum writers. It
// never offers file creation or shell.
func OpenEditable(path string) (*Workspace, error) {
	if !SupportsEdit() {
		return nil, errors.New("workspace writes are not supported on this platform")
	}
	w, err := Open(path)
	if err != nil {
		return nil, err
	}
	w.enableEdits()
	return w, nil
}

func (w *Workspace) enableEdits() {
	w.key = make([]byte, 32)
	rand.Read(w.key)
}

func (w *Workspace) takeWriter() (*os.File, error) {
	dir, err := w.root.Open(".")
	if err != nil {
		return nil, accessError(err)
	}
	if err := lockDir(dir); err != nil {
		closeReadOnly(dir)
		return nil, err
	}
	if !namesDir(w.root.Name(), dir) {
		_ = releaseDir(dir) // the moved workspace is the error to report
		return nil, ErrMoved
	}
	return dir, nil
}

func namesDir(path string, dir *os.File) bool {
	held, err := dir.Stat()
	if err != nil {
		return false
	}
	named, err := os.Stat(path)
	return err == nil && os.SameFile(held, named)
}

// Close releases the Workspace root and, if writable, its writer slot. Later
// calls fail.
func (w *Workspace) Close() error {
	if w.cancel != nil {
		w.cancel()
	}
	var lockErr error
	if w.lock != nil {
		// Wait for a running mutation or command to settle.
		w.mu <- struct{}{}
		defer func() { <-w.mu }()
		lockErr = releaseDir(w.lock)
	}
	return errors.Join(w.root.Close(), lockErr)
}

type tool func(context.Context, json.RawMessage) (any, error)

// Call runs the named Tool with JSON arguments and returns its JSON result.
// On error the result is empty and the error message is safe to show.
func (w *Workspace) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	var run tool
	switch {
	case name == "list":
		run = w.list
	case name == "read":
		run = w.read
	case name == "find":
		run = w.find
	case name == "grep":
		run = w.grep
	case name == "write" && w.lock != nil:
		run = w.write
	case name == "edit" && w.key != nil:
		run = w.edit
	case name == "shell" && w.stop != nil:
		run = w.shell
	case w.stop != nil:
		return "", errors.New("unknown tool: available tools are list, read, find, grep, write, edit and shell")
	case w.lock != nil:
		return "", errors.New("unknown tool: available tools are list, read, find, grep, write and edit")
	case w.key != nil:
		return "", errors.New("unknown tool: available tools are list, read, find, grep and edit")
	default:
		return "", errors.New("unknown tool: available tools are list, read, find and grep")
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%s: %w", name, errCancelled)
	}
	res, err := run(ctx, args)
	var ae argError
	if errors.As(err, &ae) {
		return "", fmt.Errorf("%s: invalid arguments: %w", name, ae)
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(res); err != nil {
		return "", fmt.Errorf("%s: encode result failed", name)
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

type argError string

func (e argError) Error() string { return string(e) }

// decode strictly decodes one JSON object into v; usage describes it.
func decode(raw json.RawMessage, v any, usage string) error {
	switch {
	case len(raw) > maxArgsBytes:
		return argError(fmt.Sprintf("arguments are larger than %d bytes", maxArgsBytes))
	case !utf8.Valid(raw):
		return argError("arguments are not valid UTF-8")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return argError("want a JSON object " + usage)
	}
	if _, err := dec.Token(); err != io.EOF {
		return argError("unexpected data after the arguments object")
	}
	return nil
}

func checkPath(p *string) error {
	switch {
	case p == nil || *p == "":
		return argError(`path is required; use "." for the workspace root`)
	case len(*p) > maxPathBytes:
		return argError(fmt.Sprintf("path is longer than %d bytes", maxPathBytes))
	case strings.IndexByte(*p, 0) >= 0:
		return argError("path contains invalid characters")
	}
	return nil
}

func parsePage(raw json.RawMessage) (string, int64, error) {
	var a struct {
		Path   *string `json:"path"`
		Offset *int64  `json:"offset"`
	}
	if err := decode(raw, &a, `{"path": string, "offset"?: non-negative integer}`); err != nil {
		return "", 0, err
	}
	if err := checkPath(a.Path); err != nil {
		return "", 0, err
	}
	var offset int64
	if a.Offset != nil {
		offset = *a.Offset
	}
	if offset < 0 {
		return "", 0, argError("offset must not be negative")
	}
	return *a.Path, offset, nil
}

var (
	errOutside    = errors.New("path is outside the workspace or cannot be accessed")
	errNotFound   = errors.New("path not found")
	errPermission = errors.New("permission denied")
	errClosed     = errors.New("workspace is closed")
	errNotDir     = errors.New("path is not a directory")
	errNotRegular = errors.New("path is not a regular file")
	errCancelled  = errors.New("cancelled")
	errExists     = errors.New("path already exists; read it and pass its revision to replace it")
	errStale      = errors.New("revision does not match the current file; read it again")
	errSymlink    = errors.New("path is a symlink; write to the path it points to instead")
	errNotFile    = errors.New("path must name a file")
	errText       = errors.New("content must be UTF-8 text without NUL bytes")
	errTooLarge   = fmt.Errorf("content is larger than %d bytes", MaxFileBytes)
	errFileLarge  = fmt.Errorf("file is larger than %d bytes and cannot be replaced", MaxFileBytes)
)

// accessError maps a filesystem error to a fixed message without host paths.
func accessError(err error) error {
	switch {
	case errors.Is(err, os.ErrClosed):
		return errClosed
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return errNotFound
	case errors.Is(err, fs.ErrPermission):
		return errPermission
	default:
		return errOutside
	}
}

// openKind opens path in root only if it is a directory (wantDir) or a
// regular file. It checks the kind before opening so FIFOs and devices are
// never opened, opens non-blocking in case the path was swapped meanwhile,
// and rechecks the kind of what was actually opened.
func openKind(root *os.Root, path string, wantDir bool) (*os.File, fs.FileInfo, error) {
	if filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
		return nil, nil, errOutside
	}
	kindErr := errNotRegular
	if wantDir {
		kindErr = errNotDir
	}
	ok := func(fi fs.FileInfo) bool {
		if wantDir {
			return fi.IsDir()
		}
		return fi.Mode().IsRegular()
	}
	fi, err := root.Stat(path)
	if err != nil {
		return nil, nil, accessError(err)
	}
	if !ok(fi) {
		return nil, nil, kindErr
	}
	f, err := root.OpenFile(path, os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return nil, nil, accessError(err)
	}
	fi, err = f.Stat()
	if err != nil {
		_ = f.Close() // read-only; the stat error is the one to report
		return nil, nil, accessError(err)
	}
	if !ok(fi) {
		_ = f.Close() // read-only; nothing was written
		return nil, nil, kindErr
	}
	return f, fi, nil
}

type listEntry struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size *int64 `json:"size,omitempty"`
}

type listResult struct {
	Path       string      `json:"path"`
	Offset     int64       `json:"offset"`
	Total      int64       `json:"total"`
	Entries    []listEntry `json:"entries"`
	NextOffset *int64      `json:"next_offset,omitempty"`
}

func (w *Workspace) list(_ context.Context, raw json.RawMessage) (any, error) {
	path, offset, err := parsePage(raw)
	if err != nil {
		return nil, err
	}
	f, _, err := openKind(w.root, path, true)
	if err != nil {
		return nil, err
	}
	defer closeReadOnly(f)
	all, err := f.ReadDir(-1)
	if err != nil {
		return nil, accessError(err)
	}
	total := int64(len(all))
	if offset > total {
		return nil, fmt.Errorf("offset is past the last entry (directory has %d entries)", total)
	}
	slices.SortFunc(all, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	page := all[offset:min(total, offset+ListPageEntries)]

	res := listResult{Path: path, Offset: offset, Total: total, Entries: make([]listEntry, 0, len(page))}
	for _, e := range page {
		le := listEntry{Name: e.Name(), Type: entryType(e.Type())}
		if le.Type == "file" {
			if info, err := e.Info(); err == nil {
				size := info.Size()
				le.Size = &size
			}
		}
		res.Entries = append(res.Entries, le)
	}
	if next := offset + int64(len(page)); next < total {
		res.NextOffset = &next
	}
	return res, nil
}

// entryType names the kind of a directory entry without following it.
func entryType(t fs.FileMode) string {
	switch {
	case t.IsDir():
		return "dir"
	case t&fs.ModeSymlink != 0:
		return "symlink"
	case t.IsRegular():
		return "file"
	}
	return "other"
}

type readResult struct {
	Path       string `json:"path"`
	Offset     int64  `json:"offset"`
	Size       int64  `json:"size"`
	Content    string `json:"content"`
	NextOffset *int64 `json:"next_offset,omitempty"`
	Revision   string `json:"revision,omitempty"`
}

func (w *Workspace) read(ctx context.Context, raw json.RawMessage) (any, error) {
	path, offset, err := parsePage(raw)
	if err != nil {
		return nil, err
	}
	f, fi, err := openKind(w.root, path, false)
	if err != nil {
		return nil, err
	}
	defer closeReadOnly(f)
	size := fi.Size()
	// A writable Workspace reads small files whole, so the page and its
	// revision describe the same content.
	var whole []byte
	var rev string
	if w.key != nil && size <= MaxFileBytes {
		all, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
		if err != nil {
			return nil, accessError(err)
		}
		if len(all) <= MaxFileBytes {
			whole, size = all, int64(len(all))
			rev = w.revision(filepath.Clean(path), all)
		}
	}
	if offset > size {
		return nil, fmt.Errorf("offset is past the end of the file (file has %d bytes)", size)
	}
	if err := ctx.Err(); err != nil {
		return nil, errCancelled
	}
	var buf []byte
	if whole != nil {
		buf = whole[offset:min(size, offset+ReadPageBytes)]
	} else {
		buf = make([]byte, min(ReadPageBytes, size-offset))
		n, err := f.ReadAt(buf, offset)
		if err != nil && err != io.EOF {
			return nil, accessError(err)
		}
		buf = buf[:n]
	}
	more := offset+int64(len(buf)) < size
	if more {
		buf = trimPartialRune(buf)
	}
	if !isText(buf) {
		return nil, errors.New("file is not UTF-8 text at this offset")
	}
	res := readResult{Path: path, Offset: offset, Size: size, Content: string(buf), Revision: rev}
	if next := offset + int64(len(buf)); more {
		res.NextOffset = &next
	}
	return res, nil
}

// trimPartialRune drops an incomplete UTF-8 sequence at the end of b so a page
// never ends inside a character.
func trimPartialRune(b []byte) []byte {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return b[:i]
			}
			break
		}
	}
	return b
}

func isText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// revision identifies content at a cleaned path, keyed so that only this
// Workspace can issue it.
func (w *Workspace) revision(clean string, content []byte) string {
	mac := hmac.New(sha256.New, w.key)
	mac.Write([]byte(filepath.ToSlash(clean)))
	mac.Write([]byte{0})
	mac.Write(content)
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

type mutationResult struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
}

func (w *Workspace) write(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Path     *string `json:"path"`
		Content  *string `json:"content"`
		Revision *string `json:"revision"`
	}
	if err := decode(raw, &a, `{"path": string, "content": string, "revision"?: string}`); err != nil {
		return nil, err
	}
	if err := checkPath(a.Path); err != nil {
		return nil, err
	}
	switch {
	case a.Content == nil:
		return nil, argError("content is required")
	case a.Revision != nil && *a.Revision == "":
		return nil, argError("revision must not be empty; omit it to create a new file")
	}
	content := []byte(*a.Content)
	if a.Revision == nil {
		return w.create(ctx, *a.Path, content)
	}
	return w.replace(ctx, *a.Path, *a.Revision, func([]byte) ([]byte, error) { return content, nil })
}

func (w *Workspace) edit(ctx context.Context, raw json.RawMessage) (any, error) {
	var a struct {
		Path     *string `json:"path"`
		Old      *string `json:"old"`
		New      *string `json:"new"`
		Revision *string `json:"revision"`
	}
	if err := decode(raw, &a, `{"path": string, "old": string, "new": string, "revision": string}`); err != nil {
		return nil, err
	}
	if err := checkPath(a.Path); err != nil {
		return nil, err
	}
	switch {
	case a.Old == nil || *a.Old == "":
		return nil, argError("old is required and must not be empty")
	case a.New == nil:
		return nil, argError(`new is required; use "" to delete the old text`)
	case *a.Old == *a.New:
		return nil, argError("new must differ from old")
	case a.Revision == nil || *a.Revision == "":
		return nil, argError("revision is required; read the file first")
	}
	old, repl := []byte(*a.Old), []byte(*a.New)
	return w.replace(ctx, *a.Path, *a.Revision, func(cur []byte) ([]byte, error) {
		if !isText(cur) {
			return nil, errText
		}
		i := bytes.Index(cur, old)
		if i < 0 {
			return nil, errors.New("old text was not found in the file; read it again")
		}
		if bytes.Contains(cur[i+1:], old) {
			return nil, errors.New("old text occurs more than once; include more surrounding text to make it unique")
		}
		return slices.Concat(cur[:i], repl, cur[i+len(old):]), nil
	})
}

// target opens the parent directory of path as its own root, pinning it for
// the whole mutation, and returns the file name within it.
func (w *Workspace) target(path string) (dir *os.Root, name, clean string, err error) {
	if filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
		return nil, "", "", errOutside
	}
	clean = filepath.Clean(path)
	parent, name := filepath.Split(clean)
	if name == "." || name == ".." {
		return nil, "", "", errNotFile
	}
	if parent == "" {
		parent = "."
	}
	dir, err = w.root.OpenRoot(parent)
	if err != nil {
		return nil, "", "", accessError(err)
	}
	return dir, name, clean, nil
}

// locked runs fn while holding this Workspace's mutation slot, stopping if
// ctx is cancelled while waiting.
func (w *Workspace) locked(ctx context.Context, fn func() (any, error)) (any, error) {
	if w.lock == nil {
		lock, err := w.takeWriter()
		if err != nil {
			return nil, err
		}
		defer func() { _ = releaseDir(lock) }() // the edit's outcome is already decided
	} else {
		select {
		case w.mu <- struct{}{}:
		case <-ctx.Done():
			return nil, errCancelled
		}
		defer func() { <-w.mu }()
	}
	if ctx.Err() != nil {
		return nil, errCancelled
	}
	return fn()
}

func checkContent(b []byte) error {
	if len(b) > MaxFileBytes {
		return errTooLarge
	}
	if !isText(b) {
		return errText
	}
	return nil
}

func (w *Workspace) create(ctx context.Context, path string, content []byte) (any, error) {
	if err := checkContent(content); err != nil {
		return nil, err
	}
	return w.locked(ctx, func() (any, error) {
		dir, name, clean, err := w.target(path)
		if err != nil {
			return nil, err
		}
		defer closeReadOnly(dir)
		tmp, err := writeTemp(dir, content, 0o644, false)
		if err != nil {
			return nil, err
		}
		// After a successful link both names exist; drop the temporary one.
		// Best effort: the outcome is decided by the link, and a leftover
		// temporary file does not change the target.
		defer func() { _ = dir.Remove(tmp) }()
		if ctx.Err() != nil {
			return nil, errCancelled
		}
		if err := dir.Link(tmp, name); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return nil, errExists
			}
			return nil, accessError(err)
		}
		return mutationResult{Path: filepath.ToSlash(clean), Revision: w.revision(clean, content)}, nil
	})
}

func (w *Workspace) replace(ctx context.Context, path, rev string, change func([]byte) ([]byte, error)) (any, error) {
	return w.locked(ctx, func() (any, error) {
		dir, name, clean, err := w.target(path)
		if err != nil {
			return nil, err
		}
		defer closeReadOnly(dir)
		cur, mode, err := readCurrent(dir, name)
		if err != nil {
			return nil, err
		}
		if !hmac.Equal([]byte(rev), []byte(w.revision(clean, cur))) {
			return nil, errStale
		}
		next, err := change(cur)
		if err != nil {
			return nil, err
		}
		if err = checkContent(next); err != nil {
			return nil, err
		}
		tmp, err := writeTemp(dir, next, mode, true)
		if err != nil {
			return nil, err
		}
		// Fails harmlessly after a successful rename; otherwise best effort,
		// as the target is unchanged either way.
		defer func() { _ = dir.Remove(tmp) }()
		// Recheck just before publishing to narrow the window for external
		// writers; Callosum writers are already excluded.
		again, _, err := readCurrent(dir, name)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(again, cur) {
			return nil, errStale
		}
		if ctx.Err() != nil {
			return nil, errCancelled
		}
		if err := dir.Rename(tmp, name); err != nil {
			return nil, accessError(err)
		}
		return mutationResult{Path: filepath.ToSlash(clean), Revision: w.revision(clean, next)}, nil
	})
}

// readCurrent returns the content and mode bits of the regular file name in
// dir, refusing symlinks and files above MaxFileBytes.
func readCurrent(dir *os.Root, name string) ([]byte, fs.FileMode, error) {
	fi, err := dir.Lstat(name)
	if err != nil {
		return nil, 0, accessError(err)
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return nil, 0, errSymlink
	}
	f, fi, err := openKind(dir, name, false)
	if err != nil {
		return nil, 0, err
	}
	defer closeReadOnly(f)
	if fi.Size() > MaxFileBytes {
		return nil, 0, errFileLarge
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, 0, accessError(err)
	}
	if len(b) > MaxFileBytes {
		return nil, 0, errFileLarge
	}
	return b, fi.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky), nil
}

// writeTemp writes content to a new, uniquely named, synced file in dir and
// returns its name. With exact, the file gets exactly mode; otherwise mode is
// reduced by the umask like any new file. On failure nothing is left behind.
func writeTemp(dir *os.Root, content []byte, mode fs.FileMode, exact bool) (string, error) {
	var name string
	var f *os.File
	var err error
	for range 8 {
		name = ".callosum-" + rand.Text()[:16] + ".tmp"
		f, err = dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
		if !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	if err != nil {
		return "", accessError(err)
	}
	_, err = f.Write(content)
	if err == nil && exact {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = dir.Remove(name) // best effort: the write error is the one to report
		return "", accessError(err)
	}
	return name, nil
}

// Digest returns the lowercase hex SHA-256 and size of the regular file at
// the workspace-relative path (slash- or OS-separated), read through the
// Workspace root, so it never leaves it. A symlink in the last element is
// not followed and is reported as not a regular file, as mutations refuse
// it. A missing file, or a missing parent, reports exists false and no
// error. Errors are fixed messages without host paths.
func (w *Workspace) Digest(path string) (sum string, size int64, exists bool, err error) {
	name := filepath.FromSlash(path)
	if path == "" || filepath.IsAbs(name) || filepath.VolumeName(name) != "" {
		return "", 0, false, errOutside
	}
	fi, err := w.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return "", 0, false, nil
	}
	if err != nil {
		return "", 0, false, accessError(err)
	}
	if !fi.Mode().IsRegular() {
		return "", 0, false, errNotRegular
	}
	f, _, err := openKind(w.root, name, false)
	if err != nil {
		return "", 0, false, err
	}
	defer closeReadOnly(f)
	h := sha256.New()
	if size, err = io.Copy(h, f); err != nil {
		return "", 0, false, accessError(err)
	}
	return hex.EncodeToString(h.Sum(nil)), size, true, nil
}

// closeReadOnly closes a file or root that was only read. Its close error is
// ignored: no buffered writes can be lost, and the result is already known.
func closeReadOnly(c io.Closer) { _ = c.Close() }
