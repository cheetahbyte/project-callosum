package inference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/codemode"
)

// Limits of the code tool.
const (
	codeTool        = "code"
	maxScriptBytes  = 32 << 10   // one script's source
	maxScriptSteps  = 10_000_000 // Starlark steps of one script
	maxScriptOutput = 56 << 10   // printed bytes kept of one script
	maxScriptMemory = 128 << 20  // bytes the interpreter process of one script may hold
	// maxScriptCompute is how long one script may compute, not counting
	// the time its nested calls take.
	maxScriptCompute = 30 * time.Second
	maxScriptError   = 4 << 10 // bytes kept of a script's failure
	scriptSilent     = "the script printed nothing; print what you need returned"
	scriptTruncated  = "\n[truncated: the script printed more than %d bytes]"
)

var (
	errNestedSteer = errors.New(steeredResult)
	errNestedStore = errors.New("work history could not be saved")
)

// runScript evaluates the script of code call c. Every call the script
// makes is validated and decided like a call of a reply, counted and
// performed as its own operation under the
// code operation info. It returns the code call's result; stopped reports
// that work history could not be saved, and nothing more may run.
func (r *run) runScript(ctx context.Context, s runInput, reqID string, c toolCall, info *ToolInfo, call toolHandler) (text string, isErr bool, outcome ToolOutcome, stopped bool) {
	var a struct {
		Script string `json:"script"`
	}
	_ = json.Unmarshal(c.args, &a)
	offered, tools := codeCatalog(s)
	n := 0

	next := func(name string, raw json.RawMessage) toolCall {
		// The parent operation ID is never shown to the model, so this call
		// ID cannot collide with a call ID from a reply.
		nc := newCall(codeTool+"/"+info.OperationID+"/"+strconv.Itoa(n), name, n, raw, offered)
		nc.parent = info.OperationID
		n++
		return nc
	}
	outcomeOf := func(ctx context.Context, nc toolCall, res performed, status opStatus) (codemode.Outcome, error) {
		switch {
		case status == opSteered:
			r.notStarted(nc)
			return codemode.Outcome{}, errNestedSteer
		case status == opStopped:
			stopped = true
			return codemode.Outcome{}, errNestedStore
		case ctx.Err() != nil:
			return codemode.Outcome{}, context.Cause(ctx)
		case res.outcome == ToolCancelled:
			return codemode.Outcome{}, context.Canceled
		case strings.HasSuffix(res.text, truncationMarker):
			return codemode.Outcome{Text: fmt.Sprintf("the result exceeded %d bytes; ask for less", maxResultBytes), Failed: true}, nil
		}
		return codemode.Outcome{Text: res.text, Failed: res.isErr}, nil
	}
	nested := func(ctx context.Context, name string, raw json.RawMessage) (string, bool, error) {
		if name == "__store" || name == "__load_value" {
			return r.codeValue(ctx, s, name, raw)
		}
		nc := next(name, raw)
		res, status := r.perform(ctx, s, reqID, nc, call)
		value, err := outcomeOf(ctx, nc, res, status)
		return value.Text, value.Failed, err
	}
	batch := func(ctx context.Context, invocations []codemode.Invocation) ([]codemode.Outcome, error) {
		calls := make([]toolCall, len(invocations))
		for i, invocation := range invocations {
			calls[i] = next(invocation.Name, invocation.Args)
		}
		return r.performCodeBatch(ctx, s, reqID, calls, call, outcomeOf)
	}
	res, err := codemode.RunWithBatch(ctx, a.Script, tools, nested, batch, codemode.Limits{Steps: maxScriptSteps, OutputBytes: maxScriptOutput, MemoryBytes: maxScriptMemory, Compute: maxScriptCompute})
	text = res.Output
	if res.Truncated {
		info.Truncated = true
		text += fmt.Sprintf(scriptTruncated, maxScriptOutput)
		if err != nil {
			text += "\n"
		}
	}
	switch {
	case stopped:
		return "", false, "", true
	case err != nil && ctx.Err() != nil:
		return text, false, ToolCancelled, false
	case err != nil:
		msg := err.Error()
		if len(msg) > maxScriptError {
			msg = strings.ToValidUTF8(msg[:maxScriptError], "") + " ..."
		}
		return text + "error: " + msg, true, ToolError, false
	case text == "":
		return scriptSilent, false, ToolOK, false
	}
	return text, false, ToolOK, false
}
