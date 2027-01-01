package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
)

// historyBlock is how much of a log History reads at a time.
const historyBlock = 64 << 10

// HistoryEntry is an entry of a log file and the byte range of its line.
type HistoryEntry struct {
	Entry
	Off, End int64
}

// History reads the entries of a log file by byte offset, a page at a time,
// without replaying the log. It sees the file as it was when it was opened:
// the header, then complete lines up to End. Lines that do not decode are
// skipped, as replay skips them.
type History struct {
	f     *os.File
	head  header
	start int64 // end of the header line
	end   int64 // end of the last complete line
}

// OpenHistory opens the log at path for reading its entries. End is the end
// of the last complete line, so a torn last line is left out.
func OpenHistory(path string) (*History, error) {
	return openHistory(path, -1)
}

// OpenHistoryAt is OpenHistory when the end of the complete lines is known,
// as Log.End reports it.
func OpenHistoryAt(path string, end int64) (*History, error) {
	return openHistory(path, end)
}

func openHistory(path string, end int64) (*History, error) {
	f, err := os.Open(path) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return nil, err
	}
	head, start, err := readHeader(bufio.NewReaderSize(io.NewSectionReader(f, 0, 1<<62), 4096))
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	h := &History{f: f, head: head, start: start}
	if end < 0 {
		if end, err = h.completeEnd(); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
	h.end = max(end, start)
	return h, nil
}

// completeEnd is the end of the last line that has its newline.
func (h *History) completeEnd() (int64, error) {
	fi, err := h.f.Stat()
	if err != nil {
		return 0, err
	}
	pos := fi.Size()
	buf := make([]byte, 4096)
	for pos > h.start {
		n := int64(len(buf))
		if pos-h.start < n {
			n = pos - h.start
		}
		b := buf[:n]
		if _, err := h.f.ReadAt(b, pos-n); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
			return pos - n + int64(i) + 1, nil
		}
		pos -= n
	}
	return h.start, nil
}

// Close closes the file backing the history reader.
func (h *History) Close() error { return h.f.Close() }

// Start is the offset of the first entry, End the end of the last one.
func (h *History) Start() int64 { return h.start }

// End returns the byte offset immediately after the last entry.
func (h *History) End() int64 { return h.end }

// ID returns the session identifier recorded in the history header.
func (h *History) ID() string { return h.head.ID }

// Cwd returns the session's initial working directory.
func (h *History) Cwd() string { return h.head.Cwd }

// PageBoundary reports whether a page may start at e. Tool results stay
// with their calls, and adjacent tool-only or thinking-only assistant turns
// stay together so that the transcript can group their activity.
func PageBoundary(e *Entry) bool {
	switch e.Kind {
	case KindMessage:
		if m := e.Message; m != nil {
			switch m.Role {
			case core.RoleTool:
				return false
			case core.RoleAssistant:
				for _, b := range m.Blocks {
					if b.Type == core.BlockText && strings.TrimSpace(b.Text) != "" {
						return true
					}
				}
			default:
				return true
			}
		}
	case KindCheck, KindCompaction, KindClient:
		return true
	}
	return false
}

// Before returns the entries that end at or before end, in file order, and
// the offset of the first: about maxBytes of lines, extended back until the
// first is a page boundary or the start of the file. A line longer than a
// block is read whole.
func (h *History) Before(end int64, maxBytes int) ([]HistoryEntry, int64, error) {
	end = min(max(end, h.start), h.end)
	var rev []HistoryEntry
	read := 0
	// seg holds the bytes from pos to the first line returned so far; it
	// ends with a newline unless it is empty.
	pos := end
	var seg []byte
	for {
		for len(seg) > 0 {
			j := bytes.LastIndexByte(seg[:len(seg)-1], '\n')
			if j < 0 && pos > h.start {
				break
			}
			line, off := seg[j+1:], pos+int64(j+1)
			e, ok := h.decodeHistory(line, off)
			read += len(line)
			if ok {
				rev = append(rev, e)
			}
			seg = seg[:j+1]
			if read >= maxBytes && ok && PageBoundary(&e.Entry) {
				return reverse(rev), off, nil
			}
		}
		if pos <= h.start {
			return reverse(rev), h.start, nil
		}
		// Read a block before pos, at least as long as what is held, so
		// that a long line costs a number of reads logarithmic in its size.
		n := min(int64(max(historyBlock, len(seg))), pos-h.start)
		buf := make([]byte, int(n)+len(seg))
		if _, err := h.f.ReadAt(buf[:n], pos-n); err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, err
		}
		copy(buf[n:], seg)
		seg, pos = buf, pos-n
	}
}

// From returns the entries from start on, in file order, and the offset
// after the last: about maxBytes of lines, extended until the next entry is
// a page boundary, and never past limit.
func (h *History) From(start, limit int64, maxBytes int) ([]HistoryEntry, int64, error) {
	start = min(max(start, h.start), h.end)
	limit = min(max(limit, start), h.end)
	var out []HistoryEntry
	pos, read := start, 0
	var carry []byte
	for pos < limit {
		n := min(int64(max(historyBlock, len(carry))), limit-pos)
		buf := make([]byte, len(carry)+int(n))
		copy(buf, carry)
		if _, err := h.f.ReadAt(buf[len(carry):], pos); err != nil && !errors.Is(err, io.EOF) {
			return nil, 0, err
		}
		lineOff := pos - int64(len(carry))
		pos += n
		rest := buf
		for {
			i := bytes.IndexByte(rest, '\n')
			if i < 0 {
				break
			}
			line := rest[:i+1]
			e, ok := h.decodeHistory(line, lineOff)
			if read >= maxBytes && ok && PageBoundary(&e.Entry) {
				return out, lineOff, nil
			}
			if ok {
				out = append(out, e)
			}
			read += len(line)
			lineOff += int64(len(line))
			rest = rest[i+1:]
		}
		carry = append([]byte(nil), rest...)
	}
	return out, pos - int64(len(carry)), nil
}

func (h *History) decodeHistory(line []byte, off int64) (HistoryEntry, bool) {
	var e HistoryEntry
	if json.Unmarshal(line, &e.Entry) != nil {
		return e, false
	}
	e.ensureID(h.ID(), off)
	e.Off, e.End = off, off+int64(len(line))
	return e, true
}

func reverse(es []HistoryEntry) []HistoryEntry {
	for i, j := 0, len(es)-1; i < j; i, j = i+1, j-1 {
		es[i], es[j] = es[j], es[i]
	}
	return es
}
