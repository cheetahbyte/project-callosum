package transport

import (
	"context"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// LocalHosts reads answering private checkout sockets without starting a runtime.
func LocalHosts(ctx context.Context, dataDir string) []wire.HostInfo {
	if !filepath.IsAbs(dataDir) {
		return nil
	}
	dir := filepath.Join(dataDir, "host")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var hosts []wire.HostInfo
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		key, ok := strings.CutSuffix(entry.Name(), ".sock")
		if !ok || len(key) != 16 || entry.Type()&os.ModeSocket == 0 {
			continue
		}
		if _, decodeErr := hex.DecodeString(key); decodeErr != nil {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		c := New(path)
		probe, cancel := context.WithTimeout(ctx, time.Second)
		info, readErr := c.Host(probe)
		cancel()
		c.CloseIdleConnections()
		if readErr != nil || !info.Durable || !filepath.IsAbs(info.Workspace) {
			continue
		}
		if expected, pathErr := SocketPath(dataDir, info.Workspace); pathErr == nil && expected == path {
			hosts = append(hosts, info)
		}
	}
	return hosts
}
