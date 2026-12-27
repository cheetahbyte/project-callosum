package runtime

import (
	"context"
	"fmt"
	"path/filepath"
)

// PlacedConversation returns a runtime for an exact conversation provisioned
// in a new checkout from this runtime's workspace. Ordinary conversations in
// other checkouts (even of the same project) do not confer this authority.
func (rt *Runtime) PlacedConversation(ctx context.Context, id string) (*Runtime, error) {
	store, origin, err := rt.openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	checkout, choice, err := conversationPlacement(ctx, store, id)
	if err != nil {
		return nil, err
	}
	if checkout == origin || placementOrigin(choice) != origin {
		return nil, ErrConversationNotFound
	}
	opt := rt.opt
	opt.Workspace = checkout
	child := New(opt)
	actual, err := child.recordedWorkspace(ctx, store)
	if err != nil || actual != checkout {
		return nil, ErrConversationNotFound
	}
	return child, nil
}

// PlacedConversationOrigin finds the source checkout of an exact conversation
// in the current checkout. An ordinary unplaced conversation has no origin.
func (rt *Runtime) PlacedConversationOrigin(ctx context.Context, id string) (string, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	checkout, choice, err := conversationPlacement(ctx, store, id)
	if err != nil {
		return "", err
	}
	if checkout != workspace {
		return "", ErrConversationNotFound
	}
	return placementOrigin(choice), nil
}

func placementOrigin(choice string) string {
	var origin, revision, branch string
	if _, err := fmt.Sscanf(choice, `worktree %q %q %q`, &origin, &revision, &branch); err != nil ||
		!filepath.IsAbs(origin) || choice != fmt.Sprintf(`worktree %q %q %q`, origin, revision, branch) {
		return ""
	}
	return origin
}
