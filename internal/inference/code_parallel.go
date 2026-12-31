package inference

import (
	"context"
	"sync"

	"github.com/cheetahbyte/project-callosum/internal/codemode"
)

const parallelWorkspaceWidth = 4

type codeOutcome func(context.Context, toolCall, performed, opStatus) (codemode.Outcome, error)

func (r *run) performCodeBatch(ctx context.Context, s runInput, reqID string, calls []toolCall, call toolHandler, outcomeOf codeOutcome) ([]codemode.Outcome, error) {
	outcomes := make([]codemode.Outcome, len(calls))
	for i := 0; i < len(calls); {
		if err := ctx.Err(); err != nil {
			return nil, context.Cause(ctx)
		}
		j := i
		for r.parallelWorkspaceReads && j < len(calls) && j-i < parallelWorkspaceWidth && workspaceBatchRead(calls[j]) {
			j++
		}
		if j-i > 1 {
			if err := r.performCodeReads(ctx, s, reqID, calls[i:j], call, outcomes[i:j], outcomeOf); err != nil {
				return nil, err
			}
			i = j
			continue
		}
		res, status := r.perform(ctx, s, reqID, calls[i], call)
		value, err := outcomeOf(ctx, calls[i], res, status)
		if err != nil {
			return nil, err
		}
		outcomes[i] = value
		i++
	}
	return outcomes, nil
}

func workspaceBatchRead(c toolCall) bool {
	if c.decision != DecisionAllowed {
		return false
	}
	switch c.name {
	case "list", "read", "find", "grep":
		return true
	default:
		return false
	}
}

func (r *run) performCodeReads(ctx context.Context, s runInput, reqID string, calls []toolCall, call toolHandler, outcomes []codemode.Outcome, outcomeOf codeOutcome) error {
	group, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	settle := make([]func() (performed, opStatus), len(calls))
	started := 0
	status := opSettled
	for i, nc := range calls {
		if ctx.Err() != nil {
			break
		}
		var info ToolInfo
		info, status = r.beginOperation(group, s, reqID, nc)
		if status != opSettled {
			cancel()
			break
		}
		started++
		wg.Go(func() { settle[i] = r.dispatchOperation(group, s, reqID, nc, call, info) })
	}
	wg.Wait()
	var firstErr error
	for i := range started {
		res, settlement := settle[i]()
		var err error
		outcomes[i], err = outcomeOf(ctx, calls[i], res, settlement)
		if firstErr == nil {
			firstErr = err
		}
	}
	if status != opSettled {
		_, err := outcomeOf(ctx, calls[started], performed{}, status)
		return err
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return firstErr
}
