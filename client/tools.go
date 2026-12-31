package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// Phases of a tool operation. One that is finished stays finished.
const (
	ToolStarted  = "started"
	ToolRunning  = "running" // repeated while a long operation works
	ToolFinished = "finished"
	// ToolUnsettled is an operation without a recorded result in a run that
	// ended. It may have taken effect.
	ToolUnsettled = wire.PhaseUnsettled
)

const (
	recoverAttempts = 8
	recoverDelay    = 50 * time.Millisecond
)

type (
	// ToolOperation is the latest state of one tool operation: a Tool with
	// its Seq, StartedAt and Effect, which are empty for an operation known
	// only from live events.
	ToolOperation = wire.ToolOperation
	// ToolPage is one page of a run's operations.
	ToolPage struct {
		Operations []ToolOperation
		Next       int64 // continues as after; 0 at the end
	}
	// RunState is everything Track knows about a run: its View and its tool
	// operations in the order they started. The zero value is ready. It
	// can be saved as JSON and tracked again later.
	RunState struct {
		View
		Tools []ToolOperation
	}
)

// Tools reads a page of a run's tool operations, in the order they started,
// also after a host restart. Begin with after 0 and continue with Next until it
// is 0. limit is at most 500; 0 selects the host's default of 200. Track reads
// the pages by itself.
func (c *Client) Tools(ctx context.Context, runID string, after int64, limit int) (ToolPage, error) {
	if runID == "" {
		return ToolPage{}, errors.New("empty run ID")
	}
	q := url.Values{"after": {strconv.FormatInt(after, 10)}}
	if limit != 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var page wire.OperationsResponse
	if err := c.t.Call(ctx, http.MethodGet, "/v1/runs/"+url.PathEscape(runID)+"/operations?"+q.Encode(), nil, &page); err != nil {
		return ToolPage{}, err
	}
	return ToolPage{Operations: page.Operations, Next: page.Next}, nil
}

// Track follows a run like Follow and keeps state complete, tools included. A
// snapshot means that events were missed; Track then reads the operations from
// the host before it goes on, so state.Tools holds each operation of the run
// once. It continues from what state holds: pass the same state to resume after
// detaching, a lost host or a restart.
//
// fn, which may be nil, sees each frame after state includes it. An error from
// fn detaches and is returned; that frame is not delivered again. Only Track may
// change state while it runs.
//
// Recovery yields the latest state of each operation, not every missed event.
// See the guide for the details that are lost.
func (c *Client) Track(ctx context.Context, runID string, state *RunState, fn func(Frame) error) error {
	from := Latest()
	if state.RunID != "" {
		if state.RunID != runID {
			return fmt.Errorf("the state is of run %s, not %s", state.RunID, runID)
		}
		from = After(state.Cursor)
	}
	_, err := c.t.Follow(ctx, runID, from, func(f Frame) error {
		if f.Snapshot != nil {
			tools, err := c.recoverTools(ctx, runID, state.Tools)
			if err != nil {
				return fmt.Errorf("recover the run's tool operations: %w", err)
			}
			state.Tools = tools
		} else if f.Event.Tool != nil && f.Cursor > state.Cursor {
			state.applyTool(*f.Event.Tool)
		}
		state.Apply(f)
		if state.Status == StatusEnded {
			state.settle()
		}
		if fn == nil {
			return nil
		}
		return fn(f)
	})
	return err
}

// recoverTools returns known brought up to date from the host. It rereads only
// what can have changed: everything after the leading finished operations.
func (c *Client) recoverTools(ctx context.Context, runID string, known []ToolOperation) ([]ToolOperation, error) {
	settled, after := 0, int64(0)
	for settled < len(known) && known[settled].Seq > 0 && known[settled].Phase == ToolFinished {
		after = known[settled].Seq
		settled++
	}
	tools := slices.Clone(known[:settled])
	for {
		page, err := c.toolsPatiently(ctx, runID, after)
		if err != nil {
			return nil, err
		}
		for _, op := range page.Operations {
			if i := indexOperation(known, op.OperationID); i >= 0 && known[i].Phase == ToolFinished {
				op.Tool = known[i].Tool // the live event says more than history
			}
			tools = append(tools, op)
		}
		if page.Next == 0 {
			return tools, nil
		}
		after = page.Next
	}
}

// toolsPatiently is Tools that outlasts a short loss of the host, as Follow
// does. Reading is safe to repeat.
func (c *Client) toolsPatiently(ctx context.Context, runID string, after int64) (ToolPage, error) {
	delay := recoverDelay
	for attempt := 1; ; attempt++ {
		page, err := c.Tools(ctx, runID, after, 0)
		var refused *Error
		if err == nil || ctx.Err() != nil || errors.As(err, &refused) || attempt == recoverAttempts {
			return page, err
		}
		select {
		case <-ctx.Done():
			return page, ctx.Err()
		case <-time.After(delay):
		}
		delay = min(2*delay, time.Second)
	}
}

func (s *RunState) applyTool(t Tool) {
	i := indexOperation(s.Tools, t.OperationID)
	if i < 0 {
		s.Tools = append(s.Tools, ToolOperation{Tool: t})
		return
	}
	// A page can already show the end of an operation whose earlier events
	// are still to come.
	if s.Tools[i].Phase != ToolFinished || t.Phase == ToolFinished {
		s.Tools[i].Tool = t
	}
}

// settle marks what an ended run left without a result.
func (s *RunState) settle() {
	for i := range s.Tools {
		if op := &s.Tools[i]; op.Phase == ToolStarted || op.Phase == ToolRunning {
			op.Phase, op.Effect = ToolUnsettled, "unknown"
		}
	}
}

// indexOperation searches from the end, where live operations are.
func indexOperation(ops []ToolOperation, id string) int {
	for i := len(ops) - 1; i >= 0; i-- {
		if ops[i].OperationID == id {
			return i
		}
	}
	return -1
}
