// Package cwd implements the tool that changes the session's working directory.
package cwd

import (
	"context"
	"encoding/json"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/prompt"
)

// Tool changes the session's working directory.
type Tool struct{}

// Spec returns the change_directory tool's description and input schema.
func (Tool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "change_directory",
		Description: "Change the session's working directory from the next reply. Bash and relative paths will use this exact directory, and its project instructions will be added to the conversation.",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "path": {"type": "string", "description": "Directory to work in, absolute or relative to the current working directory; ~ is expanded"}
  },
  "required": ["path"]
}`),
	}
}

// Run validates and applies a requested working directory change.
func (Tool) Run(_ context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	if env.Workdir == nil {
		return core.ErrorResult("Changing the working directory is not available.")
	}
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	dir, err := env.Workdir.Change(args.Path, false)
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	text := "Working directory is now " + dir
	if branch, _, repo := prompt.GitHead(dir); repo && branch != "" {
		text += " (git branch " + branch + ")"
	}
	return core.TextResult(text + ". It applies from your next reply.")
}
