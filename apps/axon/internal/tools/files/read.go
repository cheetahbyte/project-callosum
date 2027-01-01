package files

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/unix"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

var imageMIME = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

type readTool struct{}

// ReplaySafe opts in to rerunning an interrupted call on continue: it only reads.
func (readTool) ReplaySafe() bool { return true }

func (readTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "read",
		Description: "Read the contents of a file. Supports text files and images (jpg, png, gif, webp). Images are sent as attachments. For text files, output is truncated to 2000 lines or 50KB (whichever is hit first). Use offset/limit for large files. When you need the full file, continue with offset until complete.",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Path to the file to read (relative or absolute)"},
    "offset": {"type": "number", "description": "Line number to start reading from (1-indexed)"},
    "limit": {"type": "number", "description": "Maximum number of lines to read"}
  },
  "required": ["path"]
}`),
	}
}

type readArgs struct {
	Path   string   `json:"path"`
	Offset float64  `json:"offset"`
	Limit  *float64 `json:"limit"`
}

// The result is copied to an owned string before the next read reuses the buffers.
type readBuffer struct {
	args readArgs
	br   *bufio.Reader
	out  [truncate.MaxBytes + 256]byte // room for the continuation footer
}

var readBuffers = sync.Pool{New: func() any {
	return &readBuffer{br: bufio.NewReaderSize(nil, 64<<10)}
}}

func (readTool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	b := readBuffers.Get().(*readBuffer)
	defer func() {
		b.args = readArgs{}
		b.br.Reset(nil)
		readBuffers.Put(b)
	}()
	a := &b.args
	if err := json.Unmarshal(raw, a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	abs := tools.ResolvePath(env.Cwd, a.Path)
	var info unix.Stat_t
	err := unix.Stat(abs, &info)
	if errors.Is(err, os.ErrNotExist) {
		return core.ErrorResult("File not found: " + abs)
	}
	if err != nil {
		return core.ErrorResult("Cannot read file: stat " + abs + ": " + err.Error())
	}
	if info.Mode&unix.S_IFMT == unix.S_IFDIR {
		return core.ErrorResult("Path is a directory, not a file: " + abs + ". Use find or bash ls to list it.")
	}
	if mime, ok := imageMIME[strings.ToLower(filepath.Ext(abs))]; ok {
		return readImage(env, abs, mime)
	}
	if info.Mode&unix.S_IFMT == unix.S_IFREG {
		fd, err := unix.Open(abs, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		for err == unix.EINTR {
			fd, err = unix.Open(abs, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		}
		if err != nil {
			return core.ErrorResult("Cannot read file: open " + abs + ": " + err.Error())
		}
		defer func() { _ = unix.Close(fd) }()
		return b.text(ctx, regularFile(fd))
	}
	// Keep os.File's poll support for pipes and devices.
	f, err := os.Open(abs) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return core.ErrorResult("Cannot read file: " + err.Error())
	}
	defer func() { _ = f.Close() }()
	return b.text(ctx, f)
}

// Regular files need neither a poll descriptor nor a separately allocated os.File.
type regularFile int

func (fd regularFile) Read(p []byte) (int, error) {
	for {
		n, err := unix.Read(int(fd), p)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, io.EOF
		}
		return n, nil
	}
}

func (b *readBuffer) text(ctx context.Context, r io.Reader) core.ToolResult {
	b.br.Reset(r)
	start := max(1, int(b.args.Offset)) - 1
	end := -1
	if b.args.Limit != nil {
		end = start + max(0, int(*b.args.Limit))
	}
	s, err := selectLines(ctx, b.br, b.out[:0], start, end)
	if err != nil {
		return core.ErrorResult("Cannot read file: " + err.Error())
	}
	if start >= s.total && (s.total > 0 || start > 0) {
		return core.ErrorResult(fmt.Sprintf("Offset %d is beyond end of file (%d lines total)", start+1, s.total))
	}
	out := s.text
	switch {
	case s.truncated && s.kept == 0:
		return core.TextResult(fmt.Sprintf("[Line %d is %s, exceeds %s limit. Use bash: sed -n '%dp' %s | head -c %d]", start+1, truncate.FormatSize(int64(s.firstSize)), truncate.FormatSize(truncate.MaxBytes), start+1, b.args.Path, truncate.MaxBytes))
	case s.truncated:
		last := start + s.kept
		out = append(out, "\n\n[Showing lines "...)
		out = strconv.AppendInt(out, int64(start+1), 10)
		out = append(out, '-')
		out = strconv.AppendInt(out, int64(last), 10)
		out = append(out, " of "...)
		out = strconv.AppendInt(out, int64(s.total), 10)
		if s.kept != truncate.MaxLines {
			out = append(out, " ("...)
			out = append(out, readByteLimit...)
			out = append(out, " limit)"...)
		}
		out = continuation(out, last+1)
	case end >= 0 && end < s.total:
		out = append(out, "\n\n["...)
		out = strconv.AppendInt(out, int64(s.total-end), 10)
		out = append(out, " more lines in file"...)
		out = continuation(out, end+1)
	}
	return core.TextResult(string(out))
}

var readByteLimit = truncate.FormatSize(truncate.MaxBytes)

func continuation(out []byte, next int) []byte {
	out = append(out, ". Use offset="...)
	out = strconv.AppendInt(out, int64(next), 10)
	return append(out, " to continue.]"...)
}

type selection struct {
	text                   []byte
	total, kept, firstSize int
	truncated              bool
}

func selectLines(ctx context.Context, br *bufio.Reader, out []byte, start, end int) (selection, error) { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	s := selection{text: out}
	for {
		if ctx.Err() != nil {
			return s, errors.New("operation aborted")
		}
		if (end >= 0 && s.total >= end) || s.truncated || len(s.text) == truncate.MaxBytes || s.kept > truncate.MaxLines {
			extra, err := countRemaining(ctx, br)
			s.total += extra
			return s, err
		}
		line, size, err := readLine(ctx, br)
		if err == io.EOF {
			return s, nil
		}
		if err != nil {
			return s, err
		}
		s.total++
		if s.total <= start {
			continue
		}
		if s.kept == 0 {
			s.firstSize = size
		}
		// Joining lines inserts a newline before every line except the first.
		need := size
		if s.kept > 0 {
			need++
		}
		// As in truncate.Head, a final newline terminates the previous line.
		if len(s.text)+need > truncate.MaxBytes || (s.kept == truncate.MaxLines && size != 0) {
			s.truncated = true
			continue
		}
		if s.kept > 0 {
			s.text = append(s.text, '\n')
		}
		s.text = append(s.text, line...)
		s.kept++
	}
}

// A line spanning buffers is too large to return. Count its bytes without
// retaining the fragments, even when CRLF straddles the buffer boundary.
func readLine(ctx context.Context, br *bufio.Reader) ([]byte, int, error) {
	var size int
	var last byte
	for {
		p, err := br.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			if ctx.Err() != nil {
				return nil, 0, errors.New("operation aborted")
			}
			size += len(p)
			last = p[len(p)-1]
			continue
		}
		if err != nil && (err != io.EOF || size+len(p) == 0) {
			return nil, 0, err
		}
		p = bytes.TrimSuffix(p, []byte{'\n'})
		size += len(p)
		if len(p) > 0 {
			last = p[len(p)-1]
		}
		if last == '\r' {
			size--
			p = bytes.TrimSuffix(p, []byte{'\r'})
		}
		return p, size, nil
	}
}

// The continuation footer needs the line count, not the remaining text.
func countRemaining(ctx context.Context, br *bufio.Reader) (int, error) {
	n := 0
	last := byte('\n')
	for {
		if ctx.Err() != nil {
			return 0, errors.New("operation aborted")
		}
		p, err := br.Peek(br.Size())
		if len(p) > 0 {
			n += bytes.Count(p, []byte{'\n'})
			last = p[len(p)-1]
			_, _ = br.Discard(len(p))
		}
		if err == io.EOF {
			if last != '\n' {
				n++
			}
			return n, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

func readImage(env core.ToolEnv, abs, mime string) core.ToolResult {
	data, err := os.ReadFile(abs) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return core.ErrorResult("Cannot read file: " + err.Error())
	}
	if env.Blobs == nil {
		return core.ErrorResult("Cannot store image: no blob store")
	}
	name, err := env.Blobs.Put(data, filepath.Ext(abs))
	if err != nil {
		return core.ErrorResult("Cannot store image: " + err.Error())
	}
	return core.ToolResult{Blocks: []core.Block{
		{Type: core.BlockText, Text: "Read image file [" + mime + "]"},
		{Type: core.BlockImage, MIME: mime, Blob: name},
	}}
}
