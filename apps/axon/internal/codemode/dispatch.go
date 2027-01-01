// Package codemode runs Starlark scripts that call tools and collect their results.
package codemode

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// dispatcher runs the host calls of one script on their own goroutines. It
// holds only Go values, so a call that outlives its script keeps no
// interpreter state, output, or staged store alive.
type dispatcher struct {
	host  Host
	ctx   context.Context // cancelled when the script ends
	calls sync.WaitGroup
}

type hostResult struct {
	raw   json.RawMessage
	text  string
	batch []CallResult
	names []string
	count int
	err   error
}

// run starts f and waits for its result or for stop. A call that stop
// abandons finishes on its own; its result is dropped.
func (d *dispatcher) run(stop <-chan struct{}, f func(ctx context.Context, h Host) hostResult) (hostResult, bool) {
	select {
	case <-stop:
		return hostResult{}, false
	default:
	}
	out := make(chan hostResult, 1)
	d.calls.Add(1)
	go func(ctx context.Context, h Host) {
		defer d.calls.Done()
		defer func() {
			if p := recover(); p != nil {
				out <- hostResult{err: fmt.Errorf("host call panicked: %v", p)}
			}
		}()
		out <- f(ctx, h)
	}(d.ctx, d.host)
	select {
	case r := <-out:
		return r, true
	case <-stop:
		return hostResult{}, false
	}
}

// wait gives the calls still running after the script ended up to
// callWaitOnEnd to return.
func (d *dispatcher) wait() {
	done := make(chan struct{})
	go func() {
		d.calls.Wait()
		close(done)
	}()
	t := time.NewTimer(callWaitOnEnd)
	defer t.Stop()
	select {
	case <-done:
	case <-t.C:
	}
}

// warnings collects the warnings of a script's host calls until the script
// ends; a later warning is dropped.
type warnings struct {
	mu     sync.Mutex
	lines  []string
	closed bool
}

func (w *warnings) add(msg string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.lines = append(w.lines, msg)
	}
}

// close takes the lines, so that a call still holding the context keeps none alive.
func (w *warnings) close() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	lines := w.lines
	w.lines = nil
	return lines
}

type warnKey struct{}

// Warn adds a console line starting with "warning:" to the script whose host
// call runs under ctx. A call outside a script, or after it ended, ignores it.
func Warn(ctx context.Context, msg string) {
	if w, ok := ctx.Value(warnKey{}).(*warnings); ok {
		w.add(msg)
	}
}
