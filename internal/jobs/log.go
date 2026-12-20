package jobs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Output is stored as segment files named by the offset of their first
// byte. A segment is complete once its successor exists, and segments are
// only ever appended to or removed, so a reader needs no lock.
const segmentPrefix = "out-"

func segmentName(start int64) string { return fmt.Sprintf("%s%019d", segmentPrefix, start) }

// outputLog records a command's output in segments, keeping the first one
// and the two latest. After a write fails it drops everything.
type outputLog struct {
	root *os.Root
	id   string

	f        *os.File
	off      int64   // bytes stored or dropped by rotation, up to a failed write
	received int64   // bytes the command wrote, stored or not
	starts   []int64 // offsets of the kept segments; the last one is open
	err      error
}

// Write never fails: a command must not block or die because its output
// cannot be stored.
func (l *outputLog) Write(p []byte) (int, error) {
	n := len(p)
	l.received += int64(n)
	for len(p) > 0 && l.err == nil {
		if l.f == nil || l.off-l.starts[len(l.starts)-1] == SegmentBytes {
			l.err = l.rotate()
			continue
		}
		room := SegmentBytes - (l.off - l.starts[len(l.starts)-1])
		m, err := l.f.Write(p[:min(int64(len(p)), room)])
		l.off += int64(m)
		p, l.err = p[m:], err
	}
	return n, nil
}

// rotate starts the segment at the current offset and drops the oldest
// segment that is neither the first nor one of the two latest.
func (l *outputLog) rotate() error {
	if err := l.close(); err != nil {
		return err
	}
	f, err := l.root.OpenFile(path.Join(l.id, segmentName(l.off)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	l.f, l.starts = f, append(l.starts, l.off)
	if len(l.starts) > MaxOutputBytes/SegmentBytes {
		if err := l.root.Remove(path.Join(l.id, segmentName(l.starts[1]))); err != nil {
			return err
		}
		l.starts = slices.Delete(l.starts, 1, 2)
	}
	return nil
}

func (l *outputLog) close() error {
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// segments returns the offsets of the stored segments of job id, ascending.
func segments(root *os.Root, id string) []int64 {
	dir, err := root.Open(id)
	if err != nil {
		return nil
	}
	defer func() { _ = dir.Close() }() // read-only
	names, _ := dir.Readdirnames(-1)   // a partial listing only shortens the output
	var starts []int64
	for _, name := range names {
		digits, ok := strings.CutPrefix(name, segmentPrefix)
		if start, err := strconv.ParseInt(digits, 10, 64); ok && err == nil && start >= 0 {
			starts = append(starts, start)
		}
	}
	slices.Sort(starts)
	return starts
}

// outputBytes returns how many bytes the command of job id has written, as
// far as they reached a segment.
func outputBytes(root *os.Root, id string) int64 {
	starts := segments(root, id)
	if len(starts) == 0 {
		return 0
	}
	last := starts[len(starts)-1]
	info, err := root.Stat(path.Join(id, segmentName(last)))
	if err != nil {
		return last
	}
	return last + info.Size()
}

// copyOutput writes the stored output of job id from offset from to w and
// returns the offset after the last byte written and the number of bytes
// that were no longer stored. A gap is written as a line of its own.
func copyOutput(root *os.Root, id string, from int64, w io.Writer) (next, omitted int64, err error) {
	next = from
	for _, start := range segments(root, id) {
		f, err := root.Open(path.Join(id, segmentName(start)))
		if errors.Is(err, fs.ErrNotExist) {
			continue // dropped since it was listed
		}
		if err != nil {
			return next, omitted, errors.New("cannot read the stored output")
		}
		n, err := copySegment(f, start, &next, &omitted, w)
		_ = f.Close() // read-only
		if err != nil {
			return next, omitted, err
		}
		next += n
	}
	return next, omitted, nil
}

// copySegment writes the part of the segment starting at start that lies at
// or after *next, after noting a gap before it.
func copySegment(f *os.File, start int64, next, omitted *int64, w io.Writer) (int64, error) {
	if start > *next {
		gap := start - *next
		if _, err := fmt.Fprintf(w, "\n[callosum: %d bytes of output omitted]\n", gap); err != nil {
			return 0, err
		}
		*omitted += gap
		*next = start
	}
	if _, err := f.Seek(*next-start, io.SeekStart); err != nil {
		return 0, errors.New("cannot read the stored output")
	}
	return io.Copy(w, f)
}
