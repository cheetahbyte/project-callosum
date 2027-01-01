package runtime

import (
	"context"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

func (rt *Runtime) ReadAssistantChatWork(ctx context.Context, assistantID, runID string) (ConversationView, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return ConversationView{}, err
	}
	defer func() { _ = store.Close() }()
	if _, _, err = store.AssistantChatTarget(ctx, assistantID); err != nil {
		return ConversationView{}, err
	}
	works, err := store.AssistantChatWorks(ctx, assistantID)
	if err != nil {
		return ConversationView{}, err
	}
	i := slices.IndexFunc(works, func(w history.AssistantChatWork) bool { return w.RunID == runID })
	if i < 0 {
		return ConversationView{}, ErrRunNotFound
	}
	return readConversation(ctx, store, works[i].Workspace, works[i].ConversationID)
}
