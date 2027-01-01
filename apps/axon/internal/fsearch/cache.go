package fsearch

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/axon/internal/mcp"
)

// handshake is what one fsearch binary offered: its tools and usage text.
// They do not depend on the project, so the binary identifies them.
type handshake struct {
	Binary       string         `json:"binary"`
	Size         int64          `json:"size"`
	ModTime      time.Time      `json:"modTime"`
	Tools        []mcp.ToolInfo `json:"tools"`
	Instructions string         `json:"instructions"`
}

func cachePath(root string) string { return filepath.Join(root, "cache", "fsearch.json") }

// stamp is the cache key of bin: its resolved path, size, and modification time.
func stamp(bin string) (handshake, bool) {
	if resolved, err := filepath.EvalSymlinks(bin); err == nil {
		bin = resolved
	}
	st, err := os.Stat(bin)
	if err != nil {
		return handshake{}, false
	}
	return handshake{Binary: bin, Size: st.Size(), ModTime: st.ModTime()}, true
}

func readCache(root string, key handshake) (handshake, bool) {
	data, err := os.ReadFile(cachePath(root))
	if err != nil {
		return handshake{}, false
	}
	var h handshake
	if json.Unmarshal(data, &h) != nil || h.Binary != key.Binary || h.Size != key.Size || !h.ModTime.Equal(key.ModTime) || complete(h.Tools) != nil {
		return handshake{}, false
	}
	return h, true
}

// writeCache writes h through a temporary file and a rename, and leaves the
// file alone when it already holds h.
func writeCache(root string, h handshake) {
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return
	}
	data = append(data, '\n')
	path := cachePath(root)
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) { // #nosec G304 -- path is user- or session-supplied; reading it is the tool's purpose
		return
	}
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".fsearch-*.json")
	if err != nil {
		return
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
}

// warm starts the child of a client opened from the cache, and refreshes the
// cache with what the child offers, for the next session.
func (c *Client) warm(ctx context.Context, root string, key handshake) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	cl, err := c.connected(ctx)
	if err != nil {
		return
	}
	tools, err := cl.ListTools(ctx)
	if err != nil {
		return
	}
	if complete(tools) != nil {
		_ = os.Remove(cachePath(root))
		return
	}
	key.Tools, key.Instructions = tools, cl.Instructions
	writeCache(root, key)
}
