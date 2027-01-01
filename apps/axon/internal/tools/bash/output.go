package bash

import (
	"bytes"
	"fmt"
	"io"
	"os"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

const (
	tailCap      = 1 << 20
	headCap      = 24 * 1024
	headMaxLines = 800
	headMaxBytes = 20 * 1024
	tailMaxLines = 1200
	tailMaxBytes = 30 * 1024
)

// output streams everything to a blob and holds the first headCap bytes and
// the last tailCap bytes so truncated output can show both head and tail.
type output struct {
	blobs    core.BlobStore
	name     string
	file     io.WriteCloser
	fileErr  error
	closed   bool
	head     []byte
	tail     []byte
	pos      int
	wrapped  bool
	total    int64
	newlines int64
	lineLen  int64 // bytes of the line being written
	prevLen  int64 // bytes of the last completed line
}

func newOutput(blobs core.BlobStore) *output {
	o := &output{blobs: blobs}
	if blobs == nil {
		o.fileErr = fmt.Errorf("no blob store")
		return o
	}
	o.name, o.file, o.fileErr = blobs.Create(".log")
	return o
}

func (o *output) Write(p []byte) (int, error) {
	if o.file != nil && o.fileErr == nil {
		if _, err := o.file.Write(p); err != nil {
			o.fileErr = err
		}
	}
	o.total += int64(len(p))
	for rest := p; len(rest) > 0; {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			o.lineLen += int64(len(rest))
			break
		}
		o.newlines++
		o.prevLen = o.lineLen + int64(i)
		o.lineLen = 0
		rest = rest[i+1:]
	}
	if len(o.head) < headCap {
		need := headCap - len(o.head)
		if len(p) < need {
			o.head = append(o.head, p...)
		} else {
			o.head = append(o.head, p[:need]...)
		}
	}
	o.keep(p)
	return len(p), nil
}

func (o *output) keep(p []byte) {
	if len(p) >= tailCap {
		p = p[len(p)-tailCap:]
	}
	if !o.wrapped {
		if len(o.tail)+len(p) <= tailCap {
			o.tail = append(o.tail, p...)
			return
		}
		grown := make([]byte, tailCap)
		copy(grown, o.tail)
		n := copy(grown[len(o.tail):], p)
		o.tail, p, o.wrapped, o.pos = grown, p[n:], true, 0
	}
	for len(p) > 0 {
		n := copy(o.tail[o.pos:], p)
		p = p[n:]
		o.pos = (o.pos + n) % tailCap
	}
}

func (o *output) lines() int64 {
	if o.total == 0 {
		return 0
	}
	if o.lineLen > 0 {
		return o.newlines + 1
	}
	return o.newlines
}

func (o *output) lastLineLen() int64 {
	if o.lineLen > 0 {
		return o.lineLen
	}
	return o.prevLen
}

// finish closes the blob, deletes it when the output fits the limits, and
// returns the text for the model with its truncation footer. With a parser,
// the text may be trs's summary instead, and the blob is then kept.
func (o *output) finish(exit int, p *parser) (string, *core.Compression) {
	_ = o.Close()
	var text string
	if o.wrapped {
		buf := make([]byte, 0, tailCap)
		buf = append(append(buf, o.tail[o.pos:]...), o.tail[:o.pos]...)
		if i := bytes.IndexByte(buf, '\n'); i >= 0 && i < len(buf)-1 {
			buf = buf[i+1:]
		}
		o.tail = nil
		text = string(buf)
	} else {
		text = string(o.tail)
	}
	o.tail = nil
	if p == nil {
		out, _ := o.raw(text)
		return out, nil
	}
	var c *core.Compression
	switch {
	case exit != 0 && !p.onFailure:
		c = &core.Compression{Parser: p.args, Fallback: "exit", RawBytes: o.total}
	case o.total == 0:
		c = &core.Compression{Parser: p.args, Fallback: "empty"}
	case o.fileErr != nil:
		c = &core.Compression{Parser: p.args, Fallback: "nofile", RawBytes: o.total}
	default:
		var summary string
		summary, c = compress(*p, o.path(), o.total)
		if summary != "" {
			r := truncate.Tail(summary, truncate.MaxLines, truncate.MaxBytes)
			sent := r.Text + fmt.Sprintf("\n\n[Compressed with trs parse %s from %s to %s. Full output: %s]", p.args, truncate.FormatSize(o.total), truncate.FormatSize(int64(len(r.Text))), o.path())
			if int64(len(sent)) < o.total {
				c.Path, c.SentBytes = o.path(), int64(len(r.Text))
				return sent, c
			}
			c.Fallback = "larger"
		}
	}
	out, sent := o.raw(text)
	c.SentBytes = sent
	return out, c
}

// raw returns the kept output for the model with its truncation footer, and
// the size of the text it sends. When output exceeds the limits, it shows both
// the head (first root-cause errors) and the tail (final summary/status).
func (o *output) raw(text string) (string, int64) {
	r := truncate.Tail(text, truncate.MaxLines, truncate.MaxBytes)
	dropped := o.total > int64(len(text))
	if !r.Truncated && !dropped {
		o.discard()
		return r.Text, int64(len(r.Text))
	}
	total := o.lines()
	var full string
	if o.fileErr != nil {
		o.discard()
		full = "Full output could not be saved: " + o.fileErr.Error()
	} else {
		full = "Full output: " + o.path()
	}

	h := truncate.Head(string(o.head), headMaxLines, headMaxBytes)
	t := truncate.Tail(text, tailMaxLines, tailMaxBytes)
	tOffset := total - int64(t.TotalLines)
	tFirst, tLast := tOffset+int64(t.FirstLine), tOffset+int64(t.LastLine)
	if h.LastLine > 0 && int64(h.LastLine) < tFirst {
		omitted := tFirst - int64(h.LastLine) - 1
		sep := fmt.Sprintf("\n\n[... %d lines omitted (showing lines 1-%d and %d-%d of %d). %s ...]\n\n", omitted, h.LastLine, tFirst, tLast, total, full)
		out := h.Text + sep + t.Text
		return out, int64(len(h.Text) + len(t.Text))
	}

	offset := total - int64(r.TotalLines)
	first, last := offset+int64(r.FirstLine), offset+int64(r.LastLine)
	out := r.Text
	switch {
	case first == last && int64(len(r.Text)) < o.lastLineLen():
		out += fmt.Sprintf("\n\n[Showing last %s of line %d (line is %s). %s]", truncate.FormatSize(int64(len(r.Text))), last, truncate.FormatSize(o.lastLineLen()), full)
	case last-first+1 >= truncate.MaxLines:
		out += fmt.Sprintf("\n\n[Showing lines %d-%d of %d. %s]", first, last, total, full)
	default:
		out += fmt.Sprintf("\n\n[Showing lines %d-%d of %d (%s limit). %s]", first, last, total, truncate.FormatSize(truncate.MaxBytes), full)
	}
	return out, int64(len(r.Text))
}

// Close closes the blob and keeps it, so it can be the log of a command that
// moves to the background. finish still works after it.
func (o *output) Close() error {
	if o.file != nil && !o.closed {
		o.closed = true
		if err := o.file.Close(); err != nil && o.fileErr == nil {
			o.fileErr = err
		}
	}
	return nil
}

// logPath is the blob's path, "" when it could not be created.
func (o *output) logPath() string {
	if o.file == nil {
		return ""
	}
	return o.path()
}

func (o *output) path() string {
	return o.blobs.Path(o.name)
}

func (o *output) discard() {
	if o.file != nil {
		_ = os.Remove(o.path())
		o.file = nil
	}
}
