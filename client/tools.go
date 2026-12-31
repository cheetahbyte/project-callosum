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

const (
	ToolStarted   = "started"
	ToolRunning   = "running"
	ToolFinished  = "finished"
	ToolUnsettled = wire.PhaseUnsettled
)

const (
	recoverAttempts = 8
	recoverDelay    = 50 * time.Millisecond
)

type (
	ToolOperation = wire.ToolOperation
	ToolPage      struct {
		Operations []ToolOperation
		Next       int64
	}
	RunState struct {
		View
		Tools []ToolOperation
	}
)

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
				op.Tool = known[i].Tool
			}
			tools = append(tools, op)
		}
		if page.Next == 0 {
			return tools, nil
		}
		after = page.Next
	}
}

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
	if s.Tools[i].Phase != ToolFinished || t.Phase == ToolFinished {
		s.Tools[i].Tool = t
	}
}

func (s *RunState) settle() {
	for i := range s.Tools {
		if op := &s.Tools[i]; op.Phase == ToolStarted || op.Phase == ToolRunning {
			op.Phase, op.Effect = ToolUnsettled, "unknown"
		}
	}
}

func indexOperation(ops []ToolOperation, id string) int {
	for i := len(ops) - 1; i >= 0; i-- {
		if ops[i].OperationID == id {
			return i
		}
	}
	return -1
}
