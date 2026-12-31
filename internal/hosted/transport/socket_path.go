package transport

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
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
