package files

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/filelock"
)

type writeTool struct{}

func (writeTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "write",
		Description: "Write content to a file. Creates the file if it doesn't exist, overwrites if it does. Automatically creates parent directories.",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Path to the file to write (relative or absolute)"},
    "content": {"type": "string", "description": "Content to write to the file"}
  },
  "required": ["path", "content"]
}`),
	}
}

type writeArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

func (writeTool) WritesFile(env core.ToolEnv, raw json.RawMessage) string {
	var a writeArgs
	if json.Unmarshal(raw, &a) != nil || a.Path == "" {
		return ""
	}
	return tools.ResolvePath(env.Cwd, a.Path)
}

func (writeTool) Run(_ context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a writeArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	abs := tools.ResolvePath(env.Cwd, a.Path)
	if err := os.MkdirAll(filepath.Dir(abs), 0o750); err != nil {
		return core.ErrorResult("Cannot create directory: " + err.Error())
	}
	unlock := filelock.Lock(abs)
	perm := os.FileMode(0o644)
	if info, statErr := os.Stat(abs); statErr == nil {
		perm = info.Mode().Perm()
	}
	before, readErr := os.ReadFile(abs) // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
	err := os.WriteFile(abs, []byte(a.Content), perm)
	unlock()
	if err != nil {
		return core.ErrorResult("Cannot write file: " + err.Error())
	}
	r := core.TextResult("Successfully wrote to " + a.Path)
	if readErr != nil || string(before) != a.Content {
		// A rewrite can preserve lines anywhere in the file. The whole-file
		// counts describe the write, but are not a line diff.
		r.Change = &core.FileChange{Path: abs, Written: tools.Written(abs), Added: core.CountLines(a.Content),
			Removed: core.CountLines(string(before)), LineCountsUnknown: !os.IsNotExist(readErr)}
	}
	return r
}
