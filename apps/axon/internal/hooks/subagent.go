package hooks

import (
	"context"
	"encoding/json"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/core"
)

// subagentHooks are the hooks of a subagent's agent: tool events carry
// Claude Code's agent_id and agent_type fields, and the prompt and stop
// events run nothing.
type subagentHooks struct {
	r     *Runner
	added map[string]any
}

// ForSubagent returns the hooks of a subagent's agent: PreToolUse and
// PostToolUse as the runner's, with agent_id and agent_type added to the
// input; UserPromptSubmit and Stop run nothing. A nil runner gives a nil
// agent.Hooks interface, never a typed nil.
func (r *Runner) ForSubagent(agentID, agentType string) agent.Hooks {
	if r == nil {
		return nil
	}
	return &subagentHooks{r: r, added: map[string]any{"agent_id": agentID, "agent_type": agentType}}
}

func (h *subagentHooks) UserPromptSubmit(context.Context, string) (string, []string) {
	return "", nil
}

func (h *subagentHooks) PreToolUse(ctx context.Context, call core.Block, args json.RawMessage) agent.ToolDecision {
	return h.r.preToolUse(ctx, call, args, h.added)
}

func (h *subagentHooks) PostToolUse(ctx context.Context, call core.Block, args json.RawMessage, result core.ToolResult) agent.ToolDecision {
	return h.r.postToolUse(ctx, call, args, result, h.added)
}

func (h *subagentHooks) Stop(context.Context, string, bool) string { return "" }
