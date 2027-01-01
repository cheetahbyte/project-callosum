package codemode

import (
	"encoding/json"
	"fmt"
	"strings"

	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
	"go.starlark.net/starlarkstruct"

	"github.com/cheetahbyte/axon/internal/core"
)

var (
	jsonEncode = starjson.Module.Members["encode"]
	jsonDecode = starjson.Module.Members["decode"]
	// jsonModule is the predeclared json, a copy of the library module with
	// Python's names added, so that the library's own module stays unchanged.
	jsonModule = &starlarkstruct.Module{Name: "json", Members: starlark.StringDict{
		"encode":        jsonEncode,
		"decode":        jsonDecode,
		"encode_indent": starjson.Module.Members["encode_indent"],
		"indent":        starjson.Module.Members["indent"],
		"dumps":         jsonEncode,
		"loads":         jsonDecode,
	}}
)

// errorValue is what a failed tool call returns to the script: immutable,
// with the one attribute error, and encoded as {"error": message}.
type errorValue struct{ msg string }

var _ starlark.HasAttrs = (*errorValue)(nil)

func (e *errorValue) String() string        { return "tool_error(" + starlark.String(e.msg).String() + ")" }
func (e *errorValue) Type() string          { return "tool_error" }
func (e *errorValue) Freeze()               {}
func (e *errorValue) Truth() starlark.Bool  { return starlark.True }
func (e *errorValue) Hash() (uint32, error) { return starlark.String(e.msg).Hash() }
func (e *errorValue) AttrNames() []string   { return []string{"error"} }

func (e *errorValue) Attr(name string) (starlark.Value, error) {
	if name == "error" {
		return starlark.String(e.msg), nil
	}
	return nil, nil
}

func encodeJSON(thread *starlark.Thread, v starlark.Value) (string, error) {
	s, err := starlark.Call(thread, jsonEncode, starlark.Tuple{v}, nil)
	if err != nil {
		return "", err
	}
	return string(s.(starlark.String)), nil
}

func decodeJSON(thread *starlark.Thread, raw json.RawMessage) (starlark.Value, error) {
	if len(raw) == 0 {
		return starlark.None, nil
	}
	return starlark.Call(thread, jsonDecode, starlark.Tuple{starlark.String(raw)}, nil)
}

// nestedCalls checks every descriptor of a parallel call before any runs:
// a dict with exactly the keys tool, a string, and args, a dict.
func nestedCalls(thread *starlark.Thread, seq starlark.Indexable) ([]core.NestedCall, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	calls := make([]core.NestedCall, seq.Len())
	for i := range calls {
		d, ok := seq.Index(i).(*starlark.Dict)
		if !ok {
			return nil, fmt.Errorf("parallel: call %d is a %s, want a dict with the keys tool and args", i, seq.Index(i).Type())
		}
		var name starlark.String
		var args *starlark.Dict
		for _, kv := range d.Items() {
			k, _ := starlark.AsString(kv[0])
			switch k {
			case "tool":
				name, ok = kv[1].(starlark.String)
				if !ok || name == "" {
					return nil, fmt.Errorf("parallel: the tool of call %d is a %s, want a tool name", i, kv[1].Type())
				}
			case "args":
				if args, ok = kv[1].(*starlark.Dict); !ok {
					return nil, fmt.Errorf("parallel: the args of call %d are a %s, want a dict", i, kv[1].Type())
				}
			default:
				return nil, fmt.Errorf("parallel: call %d has the key %s; only tool and args are allowed", i, kv[0])
			}
		}
		if name == "" || args == nil {
			return nil, fmt.Errorf("parallel: call %d needs both tool and args", i)
		}
		raw, err := encodeJSON(thread, args)
		if err != nil {
			return nil, fmt.Errorf("parallel: the args of call %d: %v", i, err)
		}
		calls[i] = core.NestedCall{Name: string(name), Args: json.RawMessage(raw)}
	}
	return calls, nil
}

// syntaxHints maps a keyword that Starlark reserves, as the parser names the
// token it rejected, to advice about what scripts use instead.
var syntaxHints = map[string]string{
	"try":      tryHint,
	"except":   tryHint,
	"finally":  tryHint,
	"import":   importHint,
	"from":     importHint,
	"async":    asyncHint,
	"await":    asyncHint,
	"raise":    "Use fail(message) to stop the script with an error.",
	"class":    "Starlark has no classes: use dicts and functions.",
	"global":   globalHint,
	"nonlocal": globalHint,
	"load":     loadHint,
}

const (
	tryHint    = `Starlark has no try/except: a failed tool call returns a value with an error attribute; check it with hasattr(result, "error").`
	importHint = "Starlark has no imports: json, tools, and the other helpers are predeclared."
	asyncHint  = "Tool calls are synchronous: call them directly, and use parallel([...]) to run independent calls at once."
	globalHint = "Starlark has no global or nonlocal: assign module-level names at the top level, or keep shared state in a dict."
	returnHint = "There is no top-level return: output values with text(...) or print(...)."
	loadHint   = "load is a Starlark keyword: read a stored value with load_value(key)."
)

// syntaxHint returns advice for the message of a syntax error, or "".
func syntaxHint(msg string) string {
	rest, ok := strings.CutPrefix(msg, "got ")
	if f := strings.Fields(rest); ok && len(f) > 0 {
		return syntaxHints[strings.TrimSuffix(f[0], ",")]
	}
	return ""
}
