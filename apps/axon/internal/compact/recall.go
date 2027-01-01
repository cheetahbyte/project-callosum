package compact

import (
	"context"
	"encoding/json"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

// recallTool is context_recall: the original output of a collapsed tool
// result, read back from the session file.
type recallTool struct{ log *session.Log }

func (recallTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "context_recall",
		Description: "Return the full original output of a tool result that was collapsed to save context. Pass the handle shown in the collapsed result.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"handle":{"type":"string"}},"required":["handle"]}`),
	}
}

func (t recallTool) Run(_ context.Context, _ core.ToolEnv, args json.RawMessage) core.ToolResult {
	var a struct {
		Handle string `json:"handle"`
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return core.ErrorResult(err.Error())
	}
	m, ok, err := t.log.Recall(a.Handle)
	if err != nil {
		return core.ErrorResult(err.Error())
	}
	if !ok {
		return core.ErrorResult(`No collapsed output with handle "` + a.Handle + `".`)
	}
	return core.ToolResult{Blocks: m.Blocks}
}
