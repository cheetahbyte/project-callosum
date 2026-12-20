// Package localtools exposes read-only inspection of one local Workspace
// directory to a model: the "list" and "read" Tools.
//
//	ws, err := localtools.Open(dir)
//	defer ws.Close()
//	out, err := ws.Call(ctx, "read", json.RawMessage(`{"path":"go.mod"}`))
//
// Both Tools take {"path": string, "offset"?: integer}. path is required and
// relative to the Workspace root ("." is the root). offset is zero-based: an
// entry index for list, a byte offset for read. Results are compact JSON and
// bounded to one page; next_offset is present only when more remains.
//
//	list: {"path","offset","total","entries":[{"name","type","size"?}],"next_offset"?}
//	      type is "file", "dir", "symlink" or "other"; size only for files.
//	read: {"path","offset","size","content","next_offset"?}
//	      content is UTF-8 text that never ends inside a character.
//
// Containment is enforced during access by os.Root, so paths that leave the
// root, including through symlinks, are denied. Only directories and regular
// files are opened, without blocking on FIFOs or devices. Errors are fixed,
// actionable messages that contain neither host paths nor tool arguments, so
// they are safe to return to the model and to log.
//
// A Workspace is safe for concurrent use.
package localtools

import (
	"bytes"
	"context"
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

	maxPathBytes = 4096
)

// Workspace is an open Workspace root.
type Workspace struct {
	root *os.Root
}

// Open opens the directory at path as a Workspace root.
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

// Close releases the Workspace root. Later calls fail.
func (w *Workspace) Close() error {
	return w.root.Close()
}

// Call runs the named Tool with JSON arguments and returns its JSON result.
// On error the result is empty and the error message is safe to show.
func (w *Workspace) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	var run func(context.Context, string, int64) (any, error)
	switch name {
	case "list":
		run = w.list
	case "read":
		run = w.read
	default:
		return "", errors.New("unknown tool: available tools are list and read")
	}
	path, offset, err := parseArgs(args)
	if err != nil {
		return "", fmt.Errorf("%s: invalid arguments: %w", name, err)
	}
	if err := ctx.Err(); err != nil {
		return "", fmt.Errorf("%s: cancelled", name)
	}
	res, err := run(ctx, path, offset)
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

func parseArgs(raw json.RawMessage) (string, int64, error) {
	var a struct {
		Path   *string `json:"path"`
		Offset *int64  `json:"offset"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return "", 0, errors.New(`want a JSON object {"path": string, "offset"?: non-negative integer}`)
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", 0, errors.New("unexpected data after the arguments object")
	}
	switch {
	case a.Path == nil || *a.Path == "":
		return "", 0, errors.New(`path is required; use "." for the workspace root`)
	case len(*a.Path) > maxPathBytes:
		return "", 0, fmt.Errorf("path is longer than %d bytes", maxPathBytes)
	case strings.IndexByte(*a.Path, 0) >= 0 || !utf8.ValidString(*a.Path):
		return "", 0, errors.New("path contains invalid characters")
	}
	var offset int64
	if a.Offset != nil {
		offset = *a.Offset
	}
	if offset < 0 {
		return "", 0, errors.New("offset must not be negative")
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

// openKind opens path only if it is a directory (wantDir) or a regular file.
// It checks the kind before opening so FIFOs and devices are never opened,
// opens non-blocking in case the path was swapped meanwhile, and rechecks the
// kind of what was actually opened.
func (w *Workspace) openKind(path string, wantDir bool) (*os.File, fs.FileInfo, error) {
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
	fi, err := w.root.Stat(path)
	if err != nil {
		return nil, nil, accessError(err)
	}
	if !ok(fi) {
		return nil, nil, kindErr
	}
	f, err := w.root.OpenFile(path, os.O_RDONLY|nonBlock, 0)
	if err != nil {
		return nil, nil, accessError(err)
	}
	fi, err = f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, accessError(err)
	}
	if !ok(fi) {
		f.Close()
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

func (w *Workspace) list(_ context.Context, path string, offset int64) (any, error) {
	f, _, err := w.openKind(path, true)
	if err != nil {
		return nil, err
	}
	defer f.Close()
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
		le := listEntry{Name: e.Name(), Type: "other"}
		switch t := e.Type(); {
		case t.IsDir():
			le.Type = "dir"
		case t&fs.ModeSymlink != 0:
			le.Type = "symlink"
		case t.IsRegular():
			le.Type = "file"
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

type readResult struct {
	Path       string `json:"path"`
	Offset     int64  `json:"offset"`
	Size       int64  `json:"size"`
	Content    string `json:"content"`
	NextOffset *int64 `json:"next_offset,omitempty"`
}

func (w *Workspace) read(ctx context.Context, path string, offset int64) (any, error) {
	f, fi, err := w.openKind(path, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	size := fi.Size()
	if offset > size {
		return nil, fmt.Errorf("offset is past the end of the file (file has %d bytes)", size)
	}
	if err := ctx.Err(); err != nil {
		return nil, errors.New("cancelled")
	}
	buf := make([]byte, min(ReadPageBytes, size-offset))
	n, err := f.ReadAt(buf, offset)
	if err != nil && err != io.EOF {
		return nil, accessError(err)
	}
	buf = buf[:n]
	more := offset+int64(n) < size
	if more {
		buf = trimPartialRune(buf)
	}
	if !utf8.Valid(buf) || bytes.IndexByte(buf, 0) >= 0 {
		return nil, errors.New("file is not UTF-8 text at this offset")
	}
	res := readResult{Path: path, Offset: offset, Size: size, Content: string(buf)}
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
