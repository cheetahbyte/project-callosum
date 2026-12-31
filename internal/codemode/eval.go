package codemode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	starlarkjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"
	"go.starlark.net/syntax"
)

var fileOptions = &syntax.FileOptions{Set: true, While: true, TopLevelControl: true, GlobalReassign: true}

// evaluate runs script in this process, which is a worker. call performs a
// nested call through the host, and emit sends printed text to it. steps
// reports a script stopped at the step limit; otherwise err is the host's
// refusal to go on or the script's own failure with its position.
func evaluate(script string, tools []Tool, limits Limits, call func(string, json.RawMessage) (string, bool, error), batch func([]Invocation) ([]Outcome, error), emit func(string, bool)) (bool, error) {
	out := &output{limit: limits.OutputBytes, emit: emit}
	members := starlark.StringDict{}
	var hostErr error
	for _, t := range tools {
		members[t.Name] = starlark.NewBuiltin("tools."+t.Name, func(th *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
			raw, err := encodeArgs(t, args, kwargs)
			if err != nil {
				return nil, err
			}
			result, failed, err := call(t.Name, raw)
			if err != nil {
				hostErr = err
				return nil, err
			}
			if failed {
				d := starlark.NewDict(1)
				_ = d.SetKey(starlark.String("error"), starlark.String(result))
				return d, nil
			}
			return decodeResult(th, result), nil
		})
	}
	predeclared := starlark.StringDict{
		"json":  starlarkjson.Module,
		"tools": &starlarkstruct.Module{Name: "tools", Members: members},
	}
	installParallel(predeclared, tools, batch)
	installValues(predeclared, call)
	thread := &starlark.Thread{
		Name:  "code",
		Print: func(_ *starlark.Thread, msg string) { out.line(msg) },
	}
	thread.SetMaxExecutionSteps(limits.Steps)
	steps := false
	thread.OnMaxSteps = func(th *starlark.Thread) {
		steps = true
		th.Cancel("too many steps")
	}

	if err := installDiscovery(thread, tools, predeclared); err != nil {
		return false, err
	}
	_, err := starlark.ExecFileOptions(fileOptions, thread, "script", script, predeclared)
	switch {
	case err == nil:
		return false, nil
	case hostErr != nil:
		return false, hostErr
	case steps:
		return true, nil
	}
	return false, scriptError(err)
}

// scriptError describes a script's own failure with its position, without
// the Go error chain.
func scriptError(err error) error {
	if e, ok := errors.AsType[*starlark.EvalError](err); ok {
		return errors.New(strings.TrimSpace(e.Backtrace()))
	}
	return errors.New(err.Error())
}

// encodeArgs builds the JSON arguments object of one call.
func encodeArgs(t Tool, args starlark.Tuple, kwargs []starlark.Tuple) (json.RawMessage, error) {
	if len(args) == 1 && len(kwargs) == 0 {
		if d, ok := args[0].(*starlark.Dict); ok {
			args = nil
			kwargs = d.Items()
		}
	}
	if len(args) > len(t.Params) {
		return nil, fmt.Errorf("tools.%s takes at most %d positional arguments (%s), got %d", t.Name, len(t.Params), strings.Join(t.Params, ", "), len(args))
	}
	var b bytes.Buffer
	seen := map[string]bool{}
	add := func(name string, v starlark.Value) error {
		if seen[name] {
			return fmt.Errorf("tools.%s got argument %q more than once", t.Name, name)
		}
		seen[name] = true
		enc, err := encodeArgument(t, name, v)
		if err != nil || enc == nil {
			return err
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(name)
		b.Write(key)
		b.WriteByte(':')
		b.Write(enc)
		if b.Len() > maxArgsBytes {
			return fmt.Errorf("tools.%s arguments exceed %d bytes", t.Name, maxArgsBytes)
		}
		return nil
	}
	for i, v := range args {
		if err := add(t.Params[i], v); err != nil {
			return nil, err
		}
	}
	for _, kv := range kwargs {
		name, ok := starlark.AsString(kv[0])
		if !ok {
			return nil, fmt.Errorf("tools.%s argument names must be strings", t.Name)
		}
		if err := add(name, kv[1]); err != nil {
			return nil, err
		}
	}
	return json.RawMessage("{" + b.String() + "}"), nil
}

func encodeArgument(t Tool, name string, v starlark.Value) ([]byte, error) {
	var enc []byte
	switch v := v.(type) {
	case *starlark.Dict:
		if t.Name != "mcp_call" || name != "arguments" {
			return nil, fmt.Errorf("tools.%s argument %q cannot be a dict", t.Name, name)
		}
		encoded, err := starlark.Call(&starlark.Thread{}, starlarkjson.Module.Members["encode"], starlark.Tuple{v}, nil)
		if err != nil {
			return nil, err
		}
		raw, _ := starlark.AsString(encoded)
		enc = []byte(raw)
	case starlark.NoneType:
		return nil, nil
	case starlark.String:
		enc, _ = json.Marshal(string(v))
	case starlark.Bool:
		enc, _ = json.Marshal(bool(v))
	case starlark.Int:
		n, ok := v.Int64()
		if !ok {
			return nil, fmt.Errorf("tools.%s argument %q is out of range", t.Name, name)
		}
		enc, _ = json.Marshal(n)
	default:
		return nil, fmt.Errorf("tools.%s argument %q must be a string, integer, boolean or None, not %s", t.Name, name, v.Type())
	}
	return enc, nil
}

// decodeResult returns a tool result as a Starlark value when it is JSON,
// and as a string otherwise.
func decodeResult(th *starlark.Thread, result string) starlark.Value {
	v, err := starlark.Call(th, starlarkjson.Module.Members["decode"], starlark.Tuple{starlark.String(result)}, nil)
	if err != nil {
		return starlark.String(result)
	}
	return v
}

// output sends printed lines to the host up to a byte limit.
type output struct {
	emit      func(text string, truncated bool)
	limit     int
	sent      int
	truncated bool
}

func (o *output) line(msg string) {
	if o.truncated {
		return
	}
	msg += "\n"
	if room := o.limit - o.sent; len(msg) > room {
		o.truncated = true
		for room > 0 && !utf8.RuneStart(msg[room]) {
			room--
		}
		msg = msg[:max(room, 0)]
	}
	o.sent += len(msg)
	o.emit(msg, o.truncated)
}
