package inference

import (
	"context"
	"encoding/json"
)

const askUserName = "ask_user"

var userQuestionFields = []field{
	{name: "question", required: true, nonEmpty: true, maxBytes: 1000, desc: "The specific decision you need the user to make."},
	{name: "options", required: true, max: 12000, desc: "Two to six mutually exclusive choices. The user can also write a custom answer.", arrayItems: map[string]any{
		"type": "object", "required": []string{"id", "label"}, "additionalProperties": false, "properties": map[string]any{
			"id":      map[string]any{"type": "string", "description": "Stable unique option ID", "maxLength": 48},
			"label":   map[string]any{"type": "string", "description": "Short option label", "maxLength": 160},
			"preview": map[string]any{"type": "string", "description": "Optional plain-text example or tradeoffs to compare alongside the other options", "maxLength": 1200},
		},
	}},
	{name: "recommended", maxBytes: 48, desc: "Optional recommended option ID. If provided, also give a reason."},
	{name: "reason", maxBytes: 600, desc: "Why the recommended option fits the user's goal."},
}

func withAskUser(tools toolset, next toolHandler, ask func(context.Context, json.RawMessage) (string, error)) (toolset, toolHandler) {
	if ask == nil {
		return tools, next
	}
	return extend(tools, spec(askUserName, "Ask the user when you need their decision to proceed. Present distinct options, recommend one when appropriate, and optionally include plain-text side-by-side previews. Wait for the actual selection or custom reply; never infer an answer from silence.")), func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		if name == askUserName {
			return ask(ctx, args)
		}
		return next(ctx, name, args)
	}
}
