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

type outputLog struct {
	root *os.Root
	id   string

	f        *os.File
	off      int64
	received int64
	starts   []int64
	err      error
}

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
		_ = f.Close()
		if err != nil {
			return next, omitted, err
		}
		next += n
	}
	return next, omitted, nil
}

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
