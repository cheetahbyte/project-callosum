package runtime

import (
	"context"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// ReadAssistantChatWork returns the transcript of project work that an active
// assistant's main chat started, by the work's exact run ID as reported in
// TurnItem.ProjectWork. Any other run is ErrRunNotFound. Callers never name a
// workspace, and the checkout itself is not opened.
func (rt *Runtime) ReadAssistantChatWork(ctx context.Context, assistantID, runID string) (ConversationView, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return ConversationView{}, err
	}
	defer func() { _ = store.Close() }()
	if _, _, err = store.AssistantChatTarget(ctx, assistantID); err != nil {
		return ConversationView{}, err // unknown or archived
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
