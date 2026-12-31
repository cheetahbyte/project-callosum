package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// continueSideChat keeps every later turn of a side chat text-only, also
// after the run it was opened during ended.
func continueSideChat(ctx context.Context, store *history.Store, workspace string, d admission) (admission, error) {
	parent, _, err := store.SideChatParent(ctx, workspace, d.Conversation)
	if err != nil {
		return d, beginError(err, d)
	}
	if parent == "" {
		return d, nil
	}
	if d.agentOptions() {
		return d, &inference.InputError{Field: "side_chat", Message: "a side chat is text-only and takes no limits, retention, machine, MCP server, skills, attachments or questions; nothing was started or sent"}
	}
	d.sideChat = true
	return d, nil
}

func (d admission) agentOptions() bool {
	return d.Retain || d.Machine != "" || d.limited || d.MCPServerFile != "" || d.Computer != "" || len(d.Skills) > 0 || len(d.Attachments) > 0 || d.Questions
}

// conversationPlacement reads where a conversation works. A side chat has no
// placement of its own and works in its parent's checkout.
func conversationPlacement(ctx context.Context, store *history.Store, id string) (checkout, choice string, err error) {
	checkout, choice, err = store.ConversationPlacement(ctx, id)
	for err == nil && choice == "" {
		var parent string
		if _, parent, err = store.SideChatParent(ctx, checkout, id); err != nil || parent == "" {
			break
		}
		id = parent
		_, choice, err = store.ConversationPlacement(ctx, id)
	}
	return checkout, choice, err
}
