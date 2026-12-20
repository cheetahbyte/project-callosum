package localtools

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
)

// GuidanceFile is the only project guidance file a Workspace reads: AGENTS.md
// directly in its root. Parent directories are never consulted.
const GuidanceFile = "AGENTS.md"

// MaxGuidanceBytes is the largest guidance file that is loaded; a larger one
// is skipped whole rather than cut.
const MaxGuidanceBytes = 32 << 10

// Reasons a guidance file was not loaded. They are safe to show.
const (
	SkipAbsent     = "absent"      // no such file
	SkipEmpty      = "empty"       // only whitespace
	SkipTooLarge   = "too_large"   // over MaxGuidanceBytes
	SkipNotText    = "not_text"    // not UTF-8 text without NUL bytes
	SkipNotRegular = "not_regular" // a directory, FIFO, device or socket
	SkipOutside    = "outside"     // resolves outside the Workspace, such as a symlink escape
	SkipUnreadable = "unreadable"  // permission denied, closed Workspace or a read error
)

// Guidance is the project guidance file of a Workspace. It is untrusted
// content from the Workspace: it is advice, never a user instruction.
type Guidance struct {
	// Text is the exact file content when loaded, otherwise empty.
	Text string
	// Size and SHA256 describe the loaded file; they are safe to show.
	Size   int64
	SHA256 string
	// Skipped is the reason the file was not loaded, or empty.
	Skipped string
}

// Loaded reports whether the guidance was loaded.
func (g Guidance) Loaded() bool { return g.Skipped == "" }

// Guidance reads GuidanceFile from the Workspace root with the same
// containment as read: through the root, following only symlinks that stay
// inside it, opening only a regular file and never blocking on a FIFO or
// device. It never fails; a file that cannot be loaded is reported with a
// reason in Skipped.
func (w *Workspace) Guidance() Guidance { return ReadText(w.root, GuidanceFile) }

// ReadText reads the file at path in root with the checks and bounds of
// Workspace.Guidance: containment in root, a regular file opened without
// blocking, at most MaxGuidanceBytes of UTF-8 text without NUL bytes and
// not only whitespace. It never fails; a file that cannot be loaded is
// reported with a reason in Skipped. Other untrusted instruction files,
// such as skills, use it too.
func ReadText(root *os.Root, path string) Guidance {
	f, fi, err := openKind(root, path, false)
	switch {
	case errors.Is(err, errNotFound):
		return Guidance{Skipped: SkipAbsent}
	case errors.Is(err, errNotRegular):
		return Guidance{Skipped: SkipNotRegular}
	case errors.Is(err, errOutside):
		return Guidance{Skipped: SkipOutside}
	case err != nil:
		return Guidance{Skipped: SkipUnreadable}
	}
	defer closeReadOnly(f)
	if fi.Size() > MaxGuidanceBytes {
		return Guidance{Skipped: SkipTooLarge}
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxGuidanceBytes+1))
	switch {
	case err != nil:
		return Guidance{Skipped: SkipUnreadable}
	case len(b) > MaxGuidanceBytes:
		return Guidance{Skipped: SkipTooLarge}
	case !isText(b):
		return Guidance{Skipped: SkipNotText}
	case strings.TrimSpace(string(b)) == "":
		return Guidance{Skipped: SkipEmpty}
	}
	sum := sha256.Sum256(b)
	return Guidance{Text: string(b), Size: int64(len(b)), SHA256: hex.EncodeToString(sum[:])}
}
