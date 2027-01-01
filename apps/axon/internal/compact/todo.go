package compact

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

const todoStoreKey = "__axon_todos"

type todoItem struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	Status  string `json:"status"`
}

// todoTool is todo_write: a session-persistent structured task list that
// survives context compaction.
type todoTool struct{ log *session.Log }

func (todoTool) Spec() core.ToolSpec {
	return core.ToolSpec{
		Name:        "todo_write",
		Description: "Replace the session's structured task checklist for multi-step work. Persists across context compaction. Use for tasks with 3+ steps to track progress, active work, and remaining items.",
		Schema: json.RawMessage(`{
  "type": "object",
  "properties": {
    "todos": {
      "type": "array",
      "description": "Full ordered list of tasks (replaces the previous list)",
      "items": {
        "type": "object",
        "properties": {
          "id": {"type": "string", "description": "Short unique identifier"},
          "content": {"type": "string", "description": "Concise task description"},
          "status": {"type": "string", "enum": ["pending", "in_progress", "completed", "cancelled"]}
        },
        "required": ["id", "content", "status"]
      }
    }
  },
  "required": ["todos"]
}`),
	}
}

func (t todoTool) Run(ctx context.Context, _ core.ToolEnv, raw json.RawMessage) core.ToolResult {
	var a struct {
		Todos []todoItem `json:"todos"`
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	seen := make(map[string]bool, len(a.Todos))
	for i, item := range a.Todos {
		if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Content) == "" {
			return core.ErrorResult(fmt.Sprintf("todos[%d] must have non-empty id and content", i))
		}
		if seen[item.ID] {
			return core.ErrorResult(fmt.Sprintf("duplicate todo id %q", item.ID))
		}
		seen[item.ID] = true
		switch item.Status {
		case "pending", "in_progress", "completed", "cancelled":
		default:
			return core.ErrorResult(fmt.Sprintf("todos[%d] has invalid status %q", i, item.Status))
		}
	}
	encoded, err := json.Marshal(a.Todos)
	if err != nil {
		return core.ErrorResult("Failed to encode todos: " + err.Error())
	}
	if t.log != nil {
		if err := t.log.Store(ctx, map[string]json.RawMessage{todoStoreKey: encoded}); err != nil {
			return core.ErrorResult("Failed to persist todos: " + err.Error())
		}
	}
	if len(a.Todos) == 0 {
		return core.TextResult("Cleared task list.")
	}
	return core.TextResult("Updated task list:\n" + formatTodos(a.Todos))
}

func formatStoredTodos(log *session.Log) string {
	if log == nil {
		return ""
	}
	raw, ok := log.Stored(todoStoreKey)
	if !ok || len(raw) == 0 {
		return ""
	}
	var items []todoItem
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return ""
	}
	return formatTodos(items)
}

func formatTodos(items []todoItem) string {
	var b strings.Builder
	for i, item := range items {
		if i > 0 {
			b.WriteByte('\n')
		}
		mark := "[ ]"
		switch item.Status {
		case "completed":
			mark = "[x]"
		case "in_progress":
			mark = "[~]"
		case "cancelled":
			mark = "[-]"
		}
		fmt.Fprintf(&b, "- %s (%s) %s", mark, item.ID, item.Content)
	}
	return b.String()
}
