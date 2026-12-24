package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// maxSocketPath is the longest socket path that fits sun_path on darwin;
// the default path is checked against it so the user learns the fix.
const maxSocketPath = 103

// SocketPath is the default socket of the host of a canonical workspace.
func SocketPath(dataDir, workspace string) (string, error) {
	sum := sha256.Sum256([]byte(workspace))
	path := filepath.Join(dataDir, "host", hex.EncodeToString(sum[:8])+".sock")
	if len(path) > maxSocketPath {
		return "", fmt.Errorf("the default socket path %s is %d bytes, over the limit of %d; pass --socket with a shorter path or set a shorter CALLOSUM_HOME", path, len(path), maxSocketPath)
	}
	return path, nil
}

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
	path, err := SocketPath(dataDir, workspace)
	if err != nil {
		return nil, "", err
	}
	return New(path), workspace, nil
}
