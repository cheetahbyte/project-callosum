package rpc

import (
	"context"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
)

// localGrace keeps an in-process hub from ever shutting down for idleness:
// its lifetime is the lifetime of the one Client that OpenLocal returns.
const localGrace = time.Duration(1<<63 - 1)

// OpenLocal starts a session in this process and returns a Client connected
// to it through an in-memory pipe. The session runs on the same Hub and
// dispatcher as a hosted session, but owns no socket, host file, or idle
// timer. The caller sends hello (HelloWith) as with any other Client. Close
// cancels any running work, closes the session, and returns after cleanup.
func OpenLocal(ctx context.Context, opts app.Options) (*Client, error) {
	return openLocal(ctx, HubOptions{App: opts, DiscoverMCP: true})
}

func openLocal(ctx context.Context, opts HubOptions) (*Client, error) {
	hctx, cancel := context.WithCancel(ctx)
	opts.GracePeriod = localGrace
	hub, err := NewHub(hctx, opts)
	if err != nil {
		cancel()
		return nil, err
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = hub.Serve(nil)
	}()
	c, err := hub.Connect()
	if err != nil {
		cancel()
		<-served
		return nil, err
	}
	c.stop = func() {
		cancel()
		<-served
	}
	return c, nil
}
