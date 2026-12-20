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
	maxNestedCalls  = 64         // calls made by all scripts of one run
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
	errNestedLimit = fmt.Errorf("this run's limit of %d nested tool calls is spent; the call was not started", maxNestedCalls)
	errNestedSteer = errors.New(steeredResult)
	errNestedStore = errors.New("work history could not be saved")
)

// scriptTools offers nestedTools to a script, with each tool's arguments
// in canonical order.
var scriptTools = func() []codemode.Tool {
	out := make([]codemode.Tool, len(nestedTools.specs))
	for i, s := range nestedTools.specs {
		out[i].Name = s.Name
		for _, f := range toolFields[s.Name] {
			out[i].Params = append(out[i].Params, f.name)
		}
	}
	return out
}()

// runScript evaluates the script of code call c. Every call the script
// makes is validated and decided like a call of a reply, charged to the
// run's nested-call budget, and performed as its own operation under the
// code operation info. It returns the code call's result; stopped reports
// that work history could not be saved, and nothing more may run.
func (r *run) runScript(ctx context.Context, s runInput, reqID string, c toolCall, info *ToolInfo, call toolHandler) (text string, isErr bool, outcome ToolOutcome, stopped bool) {
	var a struct {
		Script string `json:"script"`
	}
	_ = json.Unmarshal(c.args, &a)
	n := 0
	nested := func(ctx context.Context, name string, raw json.RawMessage) (string, bool, error) {
		r.mu.Lock()
		spent := r.res.NestedCalls >= maxNestedCalls
		r.mu.Unlock()
		if spent {
			return "", false, errNestedLimit
		}
		// The call ID holds the code operation's ID, which the model never
		// sees, so it cannot collide with a call ID of the reply.
		nc := newCall(codeTool+"/"+info.OperationID+"/"+strconv.Itoa(n), name, n, raw, nestedTools)
		nc.parent = info.OperationID
		n++
		result, failed, outcome, status := r.perform(ctx, s, reqID, nc, call)
		switch {
		case status == opSteered:
			r.notStarted(nc)
			return "", false, errNestedSteer
		case status == opStopped:
			stopped = true
			return "", false, errNestedStore
		case outcome == ToolCancelled || ctx.Err() != nil:
			return "", false, context.Cause(ctx)
		case strings.HasSuffix(result, truncationMarker):
			return fmt.Sprintf("the result exceeded %d bytes; ask for less", maxResultBytes), true, nil
		}
		return result, failed, nil
	}
	res, err := codemode.Run(ctx, a.Script, scriptTools, nested, codemode.Limits{Steps: maxScriptSteps, OutputBytes: maxScriptOutput, MemoryBytes: maxScriptMemory, Compute: maxScriptCompute})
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
