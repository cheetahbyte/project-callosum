package mcp

import "context"

// DialStdio starts the stdio server cfg in cwd and completes the handshake.
// When cfg.Roots is set, the client offers them to the server as its roots.
// The caller closes the client.
func DialStdio(ctx context.Context, cfg ServerConfig, cwd string) (*Client, error) {
	c, err := startStdio(cfg, cwd)
	if err != nil {
		return nil, err
	}
	return connect(ctx, c, len(cfg.Roots) > 0)
}
