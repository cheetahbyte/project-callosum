package client

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/hosted/transport"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// ForConversation returns a client for the local host that owns conversation,
// or that takes new chats in rt's workspace when conversation is empty, and
// the canonical workspace that host serves. It does not connect.
func ForConversation(ctx context.Context, rt *runtime.Runtime, dataDir, conversation string) (*Client, string, error) {
	workspace, err := rt.Workspace()
	if err != nil {
		return nil, "", err
	}
	switch {
	case dataDir == "":
		return nil, "", runtime.ErrNoDataDir
	case !filepath.IsAbs(dataDir):
		return nil, "", runtime.ErrDataDirRelative
	}
	if conversation != "" {
		origin, placementErr := rt.PlacedConversationOrigin(ctx, conversation)
		if placementErr != nil && !errors.Is(placementErr, runtime.ErrConversationNotFound) {
			return nil, "", fmt.Errorf("cannot continue conversation %s: %w; nothing was sent", conversation, placementErr)
		}
		if origin != "" {
			workspace = origin
		}
	}
	path, err := transport.SocketPath(dataDir, workspace)
	if err != nil {
		return nil, "", err
	}
	return New(path), workspace, nil
}
