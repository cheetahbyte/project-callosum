package desktop

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Controller serializes access to a single desktop across paired runtimes.
type Controller struct {
	driver     Driver
	mu         sync.Mutex
	owner, run string
	idle       *time.Timer
}

// NewController wraps the installed desktop driver once, not once per connection.
func NewController(driver Driver) *Controller { return &Controller{driver: driver} }

// ErrBusy means nothing was attempted; another run controls this desktop.
var ErrBusy = errors.New("desktop is in use by another operation or run")

// Handle binds ownership to both the authenticated connection and run. A
// second caller gets an immediate refusal rather than a queued click.
func (g *Controller) Handle(ctx context.Context, owner string, r Request) (Response, error) {
	if err := ctx.Err(); err != nil {
		return Response{}, err
	}
	if owner == "" {
		return Response{}, errors.New("missing desktop owner")
	}
	switch r.Action {
	case "apps", "windows", "launch", "inspect", "click", "type", "screenshot", "release":
	default:
		return Response{}, errors.New("unsupported desktop action")
	}
	if r.Run == "" || len(r.Run) > 128 {
		return Response{}, errors.New("missing or invalid desktop run")
	}
	if !g.mu.TryLock() {
		return Response{}, ErrBusy
	}
	defer g.mu.Unlock()
	if g.owner != "" && (g.owner != owner || g.run != r.Run) {
		return Response{}, ErrBusy
	}
	if r.Action == "release" {
		return Response{}, g.release()
	}
	if g.idle != nil {
		g.idle.Stop()
	}
	g.owner, g.run = owner, r.Run
	defer g.expireAfterIdle()
	return g.driver.Act(ctx, r)
}

func (g *Controller) expireAfterIdle() {
	if g.owner == "" {
		return
	}
	// The hub may outlive a crashed CLI. A stale timer must never release the
	// next run, including when a previous callback was waiting on the lock.
	var timer *time.Timer
	timer = time.AfterFunc(5*time.Minute, func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.idle == timer {
			_ = g.release()
		}
	})
	g.idle = timer
}

func (g *Controller) release() error {
	if g.owner == "" {
		return nil
	}
	if g.idle != nil {
		g.idle.Stop()
		g.idle = nil
	}
	g.owner, g.run = "", ""
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return g.driver.Release(ctx)
}

// Disconnect runs after all in-flight operations on this connection settle.
func (g *Controller) Disconnect(owner string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.owner == owner {
		_ = g.release()
	}
}
