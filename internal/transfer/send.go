package transfer

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"
)

// abortTimeout bounds the attempt to clean up after a failed transfer.
const abortTimeout = 10 * time.Second

var errSourceChanged = errors.New("transfer: the source changed while it was being sent")

// Send copies the regular file or directory at source to destination, a new
// slash-separated path relative to the receiver's root. Missing parent
// directories are created; an existing destination is never replaced.
//
// exchange delivers one request to Receiver.Handle and returns its reply. It
// must return an error unless the receiver confirmed success, and must not
// retry. Its errors are wrapped. After any failure Send asks the receiver to
// discard the transfer, even if ctx has ended. If the reply to the final
// request was lost, the destination may exist although Send returns an error.
func Send(ctx context.Context, source, destination string, exchange func(context.Context, json.RawMessage) (json.RawMessage, error)) (err error) {
	if !validDestination(destination) {
		return errors.New("transfer: the destination must be a clean relative path")
	}
	src, err := openSource(ctx, source)
	if err != nil {
		return err
	}
	defer func() { _ = src.root.Close() }() // only read from

	id := newID()
	// call sends req and checks that the receiver confirms exactly this step.
	call := func(ctx context.Context, req request, want response) error {
		req.Transfer, want.Transfer = id, id
		raw, callErr := json.Marshal(req)
		if callErr != nil {
			return callErr
		}
		if raw, callErr = exchange(ctx, raw); callErr != nil {
			return fmt.Errorf("transfer: %s: %w", req.Action, callErr)
		}
		var got response
		if callErr = json.Unmarshal(raw, &got); callErr != nil || got != want {
			return fmt.Errorf("transfer: %s: unexpected confirmation", req.Action)
		}
		return nil
	}
	defer func() {
		if err == nil {
			return
		}
		abortCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortTimeout)
		defer cancel()
		// Best effort: the first error is the one to report, and the receiver
		// also discards the transfer on disconnect.
		_ = call(abortCtx, request{Action: actionAbort}, response{})
	}()

	if err = call(ctx, request{Action: actionBegin, Destination: destination}, response{}); err != nil {
		return err
	}
	digest := sha256.New()
	out := &chunkWriter{send: func(offset int64, data []byte) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return call(ctx, request{Action: actionChunk, Offset: offset, Data: data}, response{Size: offset + int64(len(data))})
	}}
	if err = src.archive(ctx, io.MultiWriter(digest, out)); err != nil {
		return err
	}
	if err = out.flush(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	sum := hex.EncodeToString(digest.Sum(nil))
	return call(ctx, request{Action: actionCommit, Size: out.sent, Digest: sum}, response{Size: out.sent, Digest: sum})
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails: crypto/rand ends the program instead
	return hex.EncodeToString(b)
}

// chunkWriter splits a stream into chunks of chunkBytes.
type chunkWriter struct {
	send func(offset int64, data []byte) error
	buf  []byte
	sent int64
}

func (w *chunkWriter) Write(p []byte) (int, error) {
	total := len(p)
	for len(p) > 0 {
		n := min(len(p), chunkBytes-len(w.buf))
		w.buf = append(w.buf, p[:n]...)
		p = p[n:]
		if len(w.buf) == chunkBytes {
			if err := w.flush(); err != nil {
				return total - len(p), err
			}
		}
	}
	return total, nil
}

func (w *chunkWriter) flush() error {
	if len(w.buf) == 0 {
		return nil
	}
	if err := w.send(w.sent, w.buf); err != nil {
		return err
	}
	w.sent += int64(len(w.buf))
	w.buf = w.buf[:0]
	return nil
}

// source is a checked file or directory. Reads go through root, so they stay
// inside a source directory even if it changes.
type source struct {
	root    *os.Root
	entries []sourceEntry
}

type sourceEntry struct {
	path   string // relative to root
	name   string // in the archive
	info   fs.FileInfo
	target string // of a symbolic link
}

// openSource lists what to send and refuses anything the receiver would.
func openSource(ctx context.Context, name string) (*source, error) {
	if name == "" {
		return nil, errors.New("transfer: no source given")
	}
	name = filepath.Clean(name)
	info, err := os.Lstat(name)
	if err != nil {
		return nil, fmt.Errorf("transfer: source: %w", err)
	}
	dir := name
	switch {
	case info.IsDir():
	case info.Mode().IsRegular():
		dir = filepath.Dir(name)
	default:
		return nil, errors.New("transfer: the source must be a regular file or a directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("transfer: source: %w", err)
	}
	src := &source{root: root}
	if info.IsDir() {
		err = src.scan(ctx)
	} else {
		src.entries = []sourceEntry{{path: filepath.Base(name), name: topName, info: info}}
		err = checkSize(info.Size())
	}
	if err != nil {
		_ = root.Close() // only read from
		return nil, err
	}
	return src, nil
}

func checkSize(size int64) error {
	if size > maxBytes {
		return errors.New("transfer: the source is larger than 4 GiB")
	}
	return nil
}

func (s *source) scan(ctx context.Context) error {
	var size int64
	return fs.WalkDir(s.root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("transfer: source: %w", err)
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if !fs.ValidPath(name) {
			return fmt.Errorf("transfer: source: %q is not a valid UTF-8 name", name)
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("transfer: source: %w", err)
		}
		e := sourceEntry{path: name, name: path.Join(topName, name), info: info}
		switch {
		case info.IsDir():
		case info.Mode().IsRegular():
			size += info.Size()
		case info.Mode().Type() == fs.ModeSymlink:
			if e.target, err = s.root.Readlink(name); err != nil {
				return fmt.Errorf("transfer: source: %w", err)
			}
			size += int64(len(e.target))
			if len(e.target) > maxLinkBytes || !linkStaysInside(s.root, name) {
				return fmt.Errorf("transfer: source: symbolic link %q does not lead to a file inside the source directory", name)
			}
		default:
			return fmt.Errorf("transfer: source: %q is not a file, directory or symbolic link", name)
		}
		if s.entries = append(s.entries, e); len(s.entries) > maxEntries {
			return fmt.Errorf("transfer: the source has more than %d entries", maxEntries)
		}
		return checkSize(size)
	})
}

// linkStaysInside reports whether following the link name, and any links on
// the way, reaches something that exists without ever leaving root.
func linkStaysInside(root *os.Root, name string) bool {
	_, err := root.Stat(name)
	return err == nil
}

func (s *source) archive(ctx context.Context, out io.Writer) error {
	w := zip.NewWriter(out)
	for _, e := range s.entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		mode := fs.FileMode(0o600)
		switch {
		case e.info.IsDir():
			h.Name += "/"
			mode = fs.ModeDir | 0o700
		case e.target != "":
			mode = fs.ModeSymlink | 0o700
		case e.info.Mode()&0o100 != 0:
			mode = 0o700
		}
		h.SetMode(mode)
		f, err := w.CreateHeader(h)
		if err != nil {
			return err
		}
		switch {
		case e.info.IsDir():
		case e.target != "":
			_, err = io.WriteString(f, e.target)
		default:
			err = s.copyFile(ctx, f, e)
		}
		if err != nil {
			return err
		}
	}
	return w.Close()
}

func (s *source) copyFile(ctx context.Context, w io.Writer, e sourceEntry) error {
	f, err := s.root.Open(e.path)
	if err != nil {
		return fmt.Errorf("transfer: source: %w", err)
	}
	defer func() { _ = f.Close() }() // only read from
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("transfer: source: %w", err)
	}
	if !os.SameFile(info, e.info) || info.Size() != e.info.Size() || !info.ModTime().Equal(e.info.ModTime()) {
		return errSourceChanged
	}
	// One byte more than expected reveals a file that is still growing.
	n, err := io.Copy(w, checkedReader{ctx.Err, io.LimitReader(f, info.Size()+1)})
	if err != nil {
		return err
	}
	if n != info.Size() {
		return errSourceChanged
	}
	return nil
}
