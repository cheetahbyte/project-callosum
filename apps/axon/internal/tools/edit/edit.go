package edit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/filelock"
)

func init() { tools.Register(tool{}) }

const description = "Edit a single file using exact text replacement. Do not include large unchanged regions just to connect distant changes."

const schema = `{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Path to the file to edit (relative or absolute)"},
    "edits": {
      "type": "array",
      "description": "One or more targeted replacements. Each edit is matched against the original file, not incrementally. Do not include overlapping or nested edits. If two changes touch the same block or nearby lines, merge them into one edit instead.",
      "items": {
        "type": "object",
        "properties": {
          "oldText": {"type": "string", "description": "Exact text for one targeted replacement. It must be unique in the original file and must not overlap with any other edits[].oldText in the same call."},
          "newText": {"type": "string", "description": "Replacement text for this targeted edit."}
        },
        "required": ["oldText", "newText"]
      }
    }
  },
  "required": ["path", "edits"]
}`

type args struct {
	Path  string `json:"path"`
	Edits []Edit `json:"edits"`
}

type tool struct{}

func (tool) Spec() core.ToolSpec {
	return core.ToolSpec{Name: "edit", Description: description, Schema: json.RawMessage(schema)}
}

func (tool) WritesFile(env core.ToolEnv, raw json.RawMessage) string {
	var a args
	if json.Unmarshal(raw, &a) != nil || a.Path == "" {
		return ""
	}
	return tools.ResolvePath(env.Cwd, a.Path)
}

func (tool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a args
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Edit tool input is invalid: " + err.Error())
	}
	if len(a.Edits) == 0 {
		return core.ErrorResult("Edit tool input is invalid. edits must contain at least one replacement.")
	}
	if ctx.Err() != nil {
		return core.ErrorResult("Operation aborted")
	}
	abs := tools.ResolvePath(env.Cwd, a.Path)
	defer filelock.Lock(abs)()
	info, err := os.Stat(abs)
	if err == nil && info.IsDir() {
		err = syscall.EISDIR
	}
	if err != nil {
		return core.ErrorResult(fmt.Sprintf("Could not edit file: %s. %s.", a.Path, describe(err)))
	}
	data, err := os.ReadFile(abs) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	if err != nil {
		return core.ErrorResult(fmt.Sprintf("Could not edit file: %s. %s.", a.Path, describe(err)))
	}
	out, added, removed, err := apply(string(data), a.Edits, a.Path)
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	if ctx.Err() != nil {
		return core.ErrorResult("Operation aborted")
	}
	if err := os.WriteFile(abs, []byte(out), info.Mode().Perm()); err != nil { // #nosec G703 -- path is the user-supplied workspace path
		return core.ErrorResult(fmt.Sprintf("Could not edit file: %s. %s.", a.Path, describe(err)))
	}
	r := core.TextResult(fmt.Sprintf("Successfully replaced %d block(s) in %s.", len(a.Edits), a.Path))
	r.Change = &core.FileChange{Path: abs, Written: tools.Written(abs), Added: added, Removed: removed}
	return r
}

func describe(err error) string {
	var errno syscall.Errno
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "Error code: ENOENT"
	case errors.Is(err, fs.ErrPermission):
		return "Error code: EACCES"
	case errors.As(err, &errno) && errno == syscall.EISDIR:
		return "Error code: EISDIR"
	}
	return err.Error()
}
