package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"

	"github.com/cheetahbyte/project-callosum/internal/attachment"
	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/desktop"
	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const screenshotName = "screenshot.png"

var (
	errNoRunScreenshot   = errors.New("no saved screenshot of this run has that operation ID; nothing was attached")
	errLocalFilesOnly    = errors.New("this chat works only on the local computer; nothing was attached")
	errReplyFileNotSaved = errors.New("the file could not be saved with the reply; nothing was attached")
)

// replyFileHandler attaches files to the reply of run runID. A run on a
// selected Computer reads only the Workspace req names, whatever the call
// says.
func (rt *Runtime) replyFileHandler(store *history.Store, workspace, runID string, req Request) func(context.Context, inference.ReplyFile) (string, error) {
	return func(ctx context.Context, f inference.ReplyFile) (string, error) {
		item, err := rt.readReplySource(ctx, workspace, runID, req, f)
		if err != nil {
			return "", err
		}
		rt.hit("before-reply-file")
		if err = ctx.Err(); err != nil {
			return "", err
		}
		if err = rt.saveReplyFile(ctx, store, runID, item); err != nil {
			if refused, ok := errors.AsType[*attachment.Error](err); ok {
				return "", refused
			}
			return "", errReplyFileNotSaved
		}
		receipt, err := json.Marshal(struct {
			Status string `json:"status"`
			Name   string `json:"name"`
			MIME   string `json:"mime"`
			Size   int64  `json:"size"`
		}{"attached", item.Name, item.MIME, item.Size})
		return string(receipt), err
	}
}

func (rt *Runtime) readReplySource(ctx context.Context, workspace, runID string, req Request, f inference.ReplyFile) (attachment.Item, error) {
	switch {
	case f.Screenshot != "":
		png, err := desktop.ReadEvidence(rt.opt.DataDir, runID, f.Screenshot)
		if err != nil {
			return attachment.Item{}, errNoRunScreenshot
		}
		return attachment.NewItem(screenshotName, png)
	case req.Computer != "":
		return fetchComputerFile(ctx, rt.opt.DataDir, req.Computer, req.ComputerWorkspace, f.Path)
	case f.Computer != "" && req.sessionLocalOnly:
		return attachment.Item{}, errLocalFilesOnly
	case f.Computer != "":
		return fetchComputerFile(ctx, rt.opt.DataDir, f.Computer, f.Workspace, f.Path)
	}
	return rt.readWorkspaceFile(workspace, f.Path, req.assistantChatID != "")
}

// readWorkspaceFile reads the regular file at the slash path rel, which no
// symlink may lead out of workspace. It refuses Callosum's private data, but
// an assistant's main chat, which works in its own private directory, may
// attach files from there.
func (rt *Runtime) readWorkspaceFile(workspace, rel string, ownDir bool) (attachment.Item, error) {
	name := attachment.CleanName(path.Base(rel))
	refuse := func(reason string) (attachment.Item, error) {
		return attachment.Item{}, &attachment.Error{Name: name, Reason: reason}
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return refuse("the workspace cannot be read")
	}
	defer func() { _ = root.Close() }()
	rel = filepath.FromSlash(rel)
	// Checked before opening, because opening a device can have effects, and
	// again on what was opened, in case the path was swapped meanwhile.
	info, err := root.Stat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return refuse("the file does not exist")
	case err != nil:
		return refuse("it cannot be read inside the workspace")
	case !info.Mode().IsRegular():
		return refuse("it is not a regular file")
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return refuse("it cannot be read inside the workspace")
	}
	defer func() { _ = f.Close() }()
	if info, err = f.Stat(); err != nil || !info.Mode().IsRegular() {
		return refuse("it is not a regular file")
	}
	// Another name of the file may be in private data, and cannot be found.
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
		return refuse("it has more than one hard link; attach a separate copy of it")
	}
	if !rt.public(workspace, rel, info, ownDir) {
		return refuse("it is private to Callosum or changed while it was read")
	}
	if info.Size() > attachment.MaxBytes {
		return refuse(attachment.TooLarge)
	}
	data, err := io.ReadAll(io.LimitReader(f, attachment.MaxBytes+1))
	if err != nil {
		return refuse("the file cannot be read")
	}
	return attachment.NewItem(name, data)
}

// public reports whether the opened file at rel is outside the directories
// that the workspace shell is denied too: the data directory and ~/.callosum,
// except the checkouts in their workspaces directories.
func (rt *Runtime) public(workspace, rel string, opened fs.FileInfo, ownDir bool) bool {
	resolved, err := filepath.EvalSymlinks(filepath.Join(workspace, rel))
	if err != nil {
		return false
	}
	if named, statErr := os.Stat(resolved); statErr != nil || !os.SameFile(named, opened) {
		return false
	}
	if ownDir {
		inside, containsErr := computer.Contains(workspace, resolved)
		return containsErr == nil && inside
	}
	private := []string{rt.opt.DataDir}
	if home, homeErr := os.UserHomeDir(); homeErr == nil && filepath.IsAbs(home) {
		private = append(private, filepath.Join(home, ".callosum"))
	}
	for _, dir := range private {
		inside, containsErr := computer.Contains(dir, resolved)
		if errors.Is(containsErr, fs.ErrNotExist) || containsErr == nil && !inside {
			continue
		}
		checkouts := filepath.Join(dir, workspacesDir)
		if info, statErr := os.Lstat(checkouts); containsErr != nil || statErr != nil || !info.IsDir() {
			return false
		}
		if inside, containsErr = computer.Contains(checkouts, resolved); containsErr != nil || !inside {
			return false
		}
	}
	return true
}
