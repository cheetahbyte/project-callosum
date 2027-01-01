package files

import (
	"context"
	"encoding/json"

	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/tools"
)

type imageTool struct{}

func (imageTool) ReplaySafe() bool { return true }

func (imageTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "image",
		Description: "View a PNG, JPEG, GIF, or WebP file as an image attachment. Use bash for text files.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"Image path (relative or absolute)"}},"required":["path"]}`),
	}
}

func (imageTool) Run(_ context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	if args.Path == "" {
		return core.ErrorResult("Invalid arguments: path is required")
	}
	img, err := attach.Load(tools.ResolvePath(env.Cwd, args.Path))
	if err != nil {
		return core.ErrorResult("Cannot read image: " + err.Error())
	}
	blocks, err := attach.Store(env.Blobs, []core.Image{img})
	if err != nil {
		return core.ErrorResult("Cannot store image: " + err.Error())
	}
	return core.ToolResult{Blocks: blocks}
}
