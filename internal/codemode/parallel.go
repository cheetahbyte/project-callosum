package codemode

import (
	"context"
	"encoding/json"
	"fmt"

	"go.starlark.net/starlark"
)

const maxBatchCalls = 32

// Invocation is an encoded nested call in a parallel batch.
type Invocation struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Outcome is one result in the same position as its invocation.
type Outcome struct {
	Text   string `json:"text"`
	Failed bool   `json:"failed,omitempty"`
}

// Batch executes a group of nested calls. It returns one outcome per input,
// in input order. An error aborts the script, as with Call.
type Batch func(context.Context, []Invocation) ([]Outcome, error)

func answerBatch(ctx context.Context, calls []Invocation, call Call, batch Batch) (frame, error) {
	if len(calls) == 0 || len(calls) > maxBatchCalls {
		return frame{}, ErrWorker
	}
	var results []Outcome
	if batch != nil {
		var err error
		results, err = batch(ctx, calls)
		if err != nil {
			return frame{}, err
		}
	} else {
		results = make([]Outcome, len(calls))
		for i, c := range calls {
			if err := ctx.Err(); err != nil {
				return frame{}, err
			}
			text, failed, err := call(ctx, c.Name, c.Args)
			if err != nil {
				return frame{}, err
			}
			results[i] = Outcome{text, failed}
		}
	}
	if err := ctx.Err(); err != nil {
		return frame{}, err
	}
	if len(results) != len(calls) {
		return frame{}, ErrWorker
	}
	for i, result := range results {
		// Allow for JSON escaping and framing without exceeding the wire cap.
		limit := maxFrameBytes/len(results) - 128
		if len(result.Text) <= limit {
			enc, err := json.Marshal(result)
			if err == nil && len(enc) <= limit {
				continue
			}
		}
		results[i] = Outcome{"the result is too large for a script", true}
	}
	return frame{Type: frameBatchResult, Results: results}, nil
}

func installParallel(predeclared starlark.StringDict, tools []Tool, batch func([]Invocation) ([]Outcome, error)) {
	catalog := make(map[string]Tool, len(tools))
	for _, tool := range tools {
		catalog[tool.Name] = tool
	}
	predeclared["parallel"] = starlark.NewBuiltin("parallel", func(th *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		var list *starlark.List
		if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &list); err != nil {
			return nil, err
		}

		windows, err := batchWindows(catalog, list)
		if err != nil {
			return nil, err
		}
		values := make([]starlark.Value, 0, list.Len())
		for _, calls := range windows {
			results, err := batch(calls)
			if err != nil {
				return nil, err
			}
			if len(results) != len(calls) {
				return nil, ErrWorker
			}
			for _, result := range results {
				values = append(values, outcomeValue(th, result.Text, result.Failed))
			}
		}
		return starlark.NewList(values), nil
	})
}

func batchWindows(catalog map[string]Tool, list *starlark.List) ([][]Invocation, error) {
	var windows [][]Invocation
	window := make([]Invocation, 0, min(list.Len(), maxBatchCalls))
	size := 128 // reserve framing
	for i := range list.Len() {
		c, err := encodeInvocation(catalog, list.Index(i))
		if err != nil {
			return nil, fmt.Errorf("parallel: call %d: %w", i, err)
		}
		encoded, err := json.Marshal(c)
		if err != nil || len(encoded)+129 > maxFrameBytes {
			return nil, fmt.Errorf("parallel: arguments are too large")
		}
		if len(window) == maxBatchCalls || size+len(encoded)+1 > maxFrameBytes {
			windows = append(windows, window)
			window = make([]Invocation, 0, min(list.Len()-i, maxBatchCalls))
			size = 128
		}
		window = append(window, c)
		size += len(encoded) + 1
	}
	if len(window) != 0 {
		windows = append(windows, window)
	}
	return windows, nil
}

func encodeInvocation(catalog map[string]Tool, v starlark.Value) (Invocation, error) {
	d, ok := v.(*starlark.Dict)
	if !ok || d.Len() != 2 {
		return Invocation{}, fmt.Errorf("expected a dict with tool and args")
	}
	name, _, _ := d.Get(starlark.String("tool"))
	key, _ := starlark.AsString(name)
	tool, ok := catalog[key]
	if !ok {
		return Invocation{}, fmt.Errorf("unknown tool %q", key)
	}
	rawArgs, _, _ := d.Get(starlark.String("args"))
	args, ok := rawArgs.(*starlark.Dict)
	if !ok {
		return Invocation{}, fmt.Errorf("args must be a dict")
	}
	raw, err := encodeArgs(tool, nil, args.Items())
	return Invocation{key, raw}, err
}

func outcomeValue(th *starlark.Thread, result string, failed bool) starlark.Value {
	if !failed {
		return decodeResult(th, result)
	}
	d := starlark.NewDict(1)
	_ = d.SetKey(starlark.String("error"), starlark.String(result))
	return d
}
