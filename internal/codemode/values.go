package codemode

import (
	"encoding/json"
	"errors"
	"fmt"

	starlarkjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
)

func installValues(predeclared starlark.StringDict, call func(string, json.RawMessage) (string, bool, error)) {
	for _, name := range []string{"store", "load_value"} {
		predeclared[name] = starlark.NewBuiltin(name, func(th *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
			var key string
			var value starlark.Value
			params := []any{"key", &key}
			if name == "store" {
				params = append(params, "value", &value)
			}
			if err := starlark.UnpackArgs(name, args, kwargs, params...); err != nil {
				return nil, err
			}
			raw, err := encodeValueArgs(th, key, value)
			if err != nil {
				return nil, err
			}
			if len(raw) > maxArgsBytes {
				return nil, fmt.Errorf("%s arguments exceed %d bytes", name, maxArgsBytes)
			}
			result, failed, err := call("__"+name, raw)
			if err != nil {
				return nil, err
			}
			if failed {
				return nil, errors.New(result)
			}
			return starlark.Call(th, starlarkjson.Module.Members["decode"], starlark.Tuple{starlark.String(result)}, nil)
		})
	}
}

func encodeValueArgs(th *starlark.Thread, key string, value starlark.Value) (json.RawMessage, error) {
	input := struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value,omitempty"`
	}{Key: key}
	if value != nil {
		v, err := starlark.Call(th, starlarkjson.Module.Members["encode"], starlark.Tuple{value}, nil)
		if err != nil {
			return nil, err
		}
		encoded, ok := starlark.AsString(v)
		if !ok {
			return nil, errors.New("json.encode returned a non-string value")
		}
		input.Value = json.RawMessage(encoded)
	}
	return json.Marshal(input)
}
