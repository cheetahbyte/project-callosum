// Package transfer copies one regular file or directory, such as a macOS app,
// to a new path under a directory on another computer.
//
// Send streams a ZIP archive in bounded JSON requests and Receiver stages,
// verifies and publishes it. The caller carries the requests; this package
// knows nothing about connections, pairing or permissions.
//
// Contents, directory structure, symbolic links that stay inside the copied
// directory, and the owner's executable bit are preserved. Received files are
// accessible to their owner only. Other permission bits, timestamps, extended
// attributes, ACLs and hard links are not preserved.
package transfer

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// chunkBytes keeps a base64-encoded chunk well inside a 1 MiB frame.
	chunkBytes = 512 << 10
	// maxBytes bounds both the archive and its expanded contents.
	maxBytes = 4 << 30
	// maxEntries bounds the files, directories and links in one transfer.
	maxEntries = 100_000
	// maxLinkBytes bounds the target of one symbolic link.
	maxLinkBytes = 4 << 10

	// topName is the archive name of the file or directory being sent. Its real
	// name is chosen by the destination.
	topName = "root"
)

const (
	actionBegin  = "begin"
	actionChunk  = "chunk"
	actionCommit = "commit"
	actionAbort  = "abort"
)

// request is one step of a transfer. The sender chooses the transfer ID, so
// it can abort even when the reply to begin was lost.
type request struct {
	Action      string `json:"action"`
	Transfer    string `json:"transfer"`
	Destination string `json:"destination,omitempty"` // begin
	Offset      int64  `json:"offset,omitempty"`      // chunk
	Data        []byte `json:"data,omitempty"`        // chunk
	Size        int64  `json:"size,omitempty"`        // commit
	Digest      string `json:"digest,omitempty"`      // commit: hex SHA-256
}

// response confirms a step by repeating what the receiver now holds.
type response struct {
	Transfer string `json:"transfer"`
	Size     int64  `json:"size"`
	Digest   string `json:"digest,omitempty"` // commit
}

// validDestination reports whether name is a clean, slash-separated path that
// stays below the directory it is relative to.
func validDestination(name string) bool {
	return name != "." && fs.ValidPath(name) && filepath.IsLocal(name)
}

// checkedReader stops a long copy as soon as check fails.
type checkedReader struct {
	check func() error
	r     io.Reader
}

func (c checkedReader) Read(p []byte) (int, error) {
	if err := c.check(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// withoutPath drops the path from a filesystem error: the message crosses to
// the other computer and may be logged there.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	var linkErr *os.LinkError
	switch {
	case errors.As(err, &pathErr):
		return pathErr.Err
	case errors.As(err, &linkErr):
		return linkErr.Err
	default:
		return err
	}
}
