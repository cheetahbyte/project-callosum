package computer

import (
	"bytes"
	"context"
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

	"github.com/cheetahbyte/project-callosum/internal/attachment"
)

// FileChunkBytes is the content of every CapFile chunk but the last. Its
// base64 form fits in one frame.
const FileChunkBytes = 512 << 10

const maxFilePath = 4096

var (
	errFileRequest = errors.New("invalid file request")
	errFilePath    = errors.New("path must name a file inside the workspace")
	errFileAccess  = errors.New("the file does not exist in the workspace or cannot be read")
	errFileKind    = errors.New("path is not a regular file")
	errFileEmpty   = errors.New("the file is empty")
	errFilePrivate = errors.New("the file is private to Callosum")
	errFileChanged = errors.New("the file or connection changed during the read")
)

// FileRequest asks for the chunk of a workspace file at Offset. Source is
// empty for the first chunk and then repeats the Source it returned.
type FileRequest struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset,omitempty"`
	Source string `json:"source,omitempty"`
}

// FileChunk is part of a file. Source identifies one version of the file on
// one connection. SHA256 covers the whole file and comes with the first chunk.
type FileChunk struct {
	Source string `json:"source"`
	SHA256 string `json:"sha256,omitempty"`
	Size   int64  `json:"size"`
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
}

type fileRoot struct {
	root *os.Root
	dir  string
}

func openFileRoot(dir string) (fileRoot, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return fileRoot{}, err
	}
	root, err := os.OpenRoot(dir)
	return fileRoot{root: root, dir: dir}, err
}

func (a *agent) performFile(ctx context.Context, op Frame) Frame {
	out := Frame{Type: TypeOutcome, ID: op.ID, Status: StatusFailed}
	source, ok := a.files[op.Workspace]
	if !ok {
		out.Error = agentErrCapability
		return out
	}
	if a.cfg.beforeCall != nil {
		a.cfg.beforeCall(ctx)
	}
	chunk, err := a.readFile(ctx, source, op)
	if err == nil {
		out.Result, err = json.Marshal(chunk)
	}
	switch {
	case ctx.Err() != nil:
		out.Status, out.Result, out.Error = StatusCancelled, nil, agentErrCancelled
	case err != nil:
		out.Error = err.Error()
	default:
		out.Status = StatusOK
	}
	return out
}

func (a *agent) readFile(ctx context.Context, source fileRoot, op Frame) (FileChunk, error) {
	var req FileRequest
	if json.Unmarshal(op.Args, &req) != nil || req.Offset < 0 || (req.Offset > 0) != (req.Source != "") {
		return FileChunk{}, errFileRequest
	}
	f, before, err := source.open(req.Path)
	if err != nil {
		return FileChunk{}, err
	}
	defer agentClose(f)
	if err = a.checkPublic(source, req.Path, before); err != nil {
		return FileChunk{}, err
	}
	size := before.Size()
	switch {
	case size == 0:
		return FileChunk{}, errFileEmpty
	case size > attachment.MaxBytes:
		return FileChunk{}, errors.New(attachment.TooLarge)
	}
	chunk := FileChunk{Source: a.fileSource(op.Workspace, req.Path, before), Size: size, Offset: req.Offset}
	if req.Source != "" && !SameSecret(req.Source, chunk.Source) {
		return FileChunk{}, errFileChanged
	}
	if req.Offset >= size {
		return FileChunk{}, errFileRequest
	}
	if req.Source == "" {
		if chunk.SHA256, err = digestFile(ctx, f, size); err != nil {
			return FileChunk{}, err
		}
	}
	chunk.Data = make([]byte, min(FileChunkBytes, size-req.Offset))
	if _, err = io.ReadFull(io.NewSectionReader(f, req.Offset, size-req.Offset), chunk.Data); err != nil {
		return FileChunk{}, errFileChanged
	}
	after, err := f.Stat()
	if err != nil || after.Size() != size || !after.ModTime().Equal(before.ModTime()) {
		return FileChunk{}, errFileChanged
	}
	return chunk, nil
}

func (r fileRoot) open(path string) (*os.File, fs.FileInfo, error) {
	if len(path) > maxFilePath || strings.ContainsRune(path, 0) || !filepath.IsLocal(path) ||
		slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "..") {
		return nil, nil, errFilePath
	}
	info, err := r.root.Stat(path)
	if err != nil {
		return nil, nil, errFileAccess
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errFileKind
	}
	f, err := r.root.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, errFileAccess
	}
	info, err = f.Stat()
	if err == nil && info.Mode().IsRegular() {
		return f, info, nil
	}
	agentClose(f)
	return nil, nil, errFileKind
}

// checkPublic refuses the pairing state and the private data that the
// connected shell is also denied. It resolves links before comparing.
func (a *agent) checkPublic(source fileRoot, path string, opened fs.FileInfo) error {
	stat, ok := opened.Sys().(*syscall.Stat_t)
	if !ok || stat.Nlink != 1 {
		return errFilePrivate
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(source.dir, path))
	if err != nil {
		return errFileChanged
	}
	named, err := os.Stat(resolved)
	if err != nil || !os.SameFile(named, opened) {
		return errFileChanged
	}
	inside, err := Contains(a.cfg.StateDir, resolved)
	if err != nil || inside {
		return errFilePrivate
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return errFilePrivate
	}
	private := filepath.Join(home, ".callosum")
	inside, err = Contains(private, resolved)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !inside) {
		return nil
	}
	worktrees := filepath.Join(private, "workspaces")
	if info, statErr := os.Lstat(worktrees); err != nil || statErr != nil || !info.IsDir() {
		return errFilePrivate
	}
	if inside, err = Contains(worktrees, resolved); err != nil || !inside {
		return errFilePrivate
	}
	return nil
}

func (a *agent) fileSource(workspace, path string, info fs.FileInfo) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q %q %q %d %d", a.owner, workspace, path, info.Size(), info.ModTime().UnixNano()))
	return hex.EncodeToString(sum[:])
}

func digestFile(ctx context.Context, f io.ReaderAt, size int64) (string, error) {
	h := sha256.New()
	for offset := int64(0); offset < size; offset += FileChunkBytes {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		length := min(FileChunkBytes, size-offset)
		if n, err := io.Copy(h, io.NewSectionReader(f, offset, length)); err != nil || n != length {
			return "", errFileChanged
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// FetchFile reads a file through exchange, which performs one CapFile
// request. It returns only complete content that matches the digest.
func FetchFile(ctx context.Context, path string, exchange func(context.Context, json.RawMessage) (json.RawMessage, error)) ([]byte, error) {
	var first FileChunk
	var data bytes.Buffer
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		offset := int64(data.Len())
		args, err := json.Marshal(FileRequest{Path: path, Offset: offset, Source: first.Source})
		if err != nil {
			return nil, err
		}
		raw, err := exchange(ctx, args)
		if err != nil {
			return nil, err
		}
		var chunk FileChunk
		if err = json.Unmarshal(raw, &chunk); err != nil {
			return nil, errFileReply
		}
		if offset == 0 {
			first = chunk
		}
		if chunk.Source == "" || chunk.Source != first.Source || chunk.Size != first.Size || chunk.Offset != offset ||
			chunk.Size <= 0 || chunk.Size > attachment.MaxBytes || int64(len(chunk.Data)) != min(FileChunkBytes, chunk.Size-offset) {
			return nil, errFileReply
		}
		data.Write(chunk.Data)
		if int64(data.Len()) == first.Size {
			break
		}
	}
	if sum := sha256.Sum256(data.Bytes()); hex.EncodeToString(sum[:]) != first.SHA256 {
		return nil, errFileReply
	}
	return data.Bytes(), nil
}

var errFileReply = errors.New("the computer returned inconsistent file content; nothing was saved")
