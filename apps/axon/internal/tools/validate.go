package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type schema struct {
	Type       string             `json:"type"`
	Properties map[string]*schema `json:"properties"`
	Required   []string           `json:"required"`
	Enum       []json.RawMessage  `json:"enum"`
	Items      *schema            `json:"items"`
}

// Validate checks args against the subset of JSON Schema the built-in tools
// use and returns them with loose types coerced: a numeric string to a number,
// "true" or "false" to a boolean, a number or boolean to a string, a single
// value to a one-element array, a JSON-encoded string to the array or object
// the schema expects, and null in an optional property dropped.
func Validate(schemaJSON, args json.RawMessage) (json.RawMessage, error) {
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage("{}")
	}
	if len(bytes.TrimSpace(schemaJSON)) == 0 {
		return args, nil
	}
	var s schema
	if err := json.Unmarshal(schemaJSON, &s); err != nil {
		return nil, fmt.Errorf("invalid tool schema: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("arguments are not valid JSON: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("arguments are not valid JSON: trailing data")
	}
	v, err := coerce(&s, v, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// CheckSchema reports an error unless schemaJSON is an object schema that
// Validate can enforce: it parses as the subset above (type, properties,
// required, enum, items), and every type is one Validate knows, or absent.
// Other keywords pass to the model but are not enforced.
func CheckSchema(schemaJSON json.RawMessage) error {
	var s schema
	if err := json.Unmarshal(schemaJSON, &s); err != nil {
		return fmt.Errorf("invalid tool schema: %w", err)
	}
	if s.Type != "object" {
		return fmt.Errorf("the parameters schema must have type object")
	}
	return checkTypes(&s, "")
}

func checkTypes(s *schema, path string) error {
	if s == nil {
		return nil
	}
	switch s.Type {
	case "", "string", "number", "integer", "boolean", "array", "object":
	default:
		return fmt.Errorf("%s: unsupported type %q", describe(path), s.Type)
	}
	for name, p := range s.Properties {
		if err := checkTypes(p, join(path, name)); err != nil {
			return err
		}
	}
	return checkTypes(s.Items, path+"[]")
}

func coerce(s *schema, v any, path string) (any, error) { //nolint:gocognit // single-pass parser/transform shares cursor state across branches; extracting helpers would add indirection
	if s == nil {
		return v, nil
	}
	var err error
	switch s.Type {
	case "string":
		switch x := v.(type) {
		case string:
		case json.Number:
			v = x.String()
		case bool:
			v = strconv.FormatBool(x)
		default:
			return nil, mismatch(path, s.Type, v)
		}
	case "number", "integer":
		v, err = coerceNumber(s.Type, v, path)
		if err != nil {
			return nil, err
		}
	case "boolean":
		switch x := v.(type) {
		case bool:
		case string:
			switch x {
			case "true":
				v = true
			case "false":
				v = false
			default:
				return nil, mismatch(path, s.Type, v)
			}
		default:
			return nil, mismatch(path, s.Type, v)
		}
	case "array":
		if str, isStr := v.(string); isStr {
			if parsed, ok := parseJSONString(str).([]any); ok {
				v = parsed
			}
		}
		items, ok := v.([]any)
		if !ok {
			if v == nil {
				return nil, mismatch(path, s.Type, v)
			}
			items = []any{v}
		}
		out := make([]any, len(items))
		for i, item := range items {
			if out[i], err = coerce(s.Items, item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return nil, err
			}
		}
		v = out
	case "object":
		if str, isStr := v.(string); isStr {
			if parsed, ok := parseJSONString(str).(map[string]any); ok {
				v = parsed
			}
		}
		obj, ok := v.(map[string]any)
		if !ok {
			return nil, mismatch(path, s.Type, v)
		}
		if v, err = coerceObject(s, obj, path); err != nil {
			return nil, err
		}
	}
	if len(s.Enum) > 0 && !inEnum(s.Enum, v) {
		return nil, fmt.Errorf("%s: must be one of %s", describe(path), enumList(s.Enum))
	}
	return v, nil
}

func parseJSONString(text string) any {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil
	}
	return v
}

func coerceObject(s *schema, obj map[string]any, path string) (map[string]any, error) {
	for _, name := range s.Required {
		if val, ok := obj[name]; !ok || val == nil {
			return nil, fmt.Errorf("missing required property %q", join(path, name))
		}
	}
	names := make([]string, 0, len(s.Properties))
	for name := range s.Properties {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make(map[string]any, len(obj))
	for name, val := range obj {
		out[name] = val
	}
	for _, name := range names {
		val, ok := obj[name]
		if !ok {
			continue
		}
		if val == nil && !slices.Contains(s.Required, name) {
			delete(out, name)
			continue
		}
		c, err := coerce(s.Properties[name], val, join(path, name))
		if err != nil {
			return nil, err
		}
		out[name] = c
	}
	return out, nil
}

func coerceNumber(typ string, v any, path string) (any, error) {
	var text string
	switch x := v.(type) {
	case json.Number:
		text = x.String()
	case string:
		text = strings.TrimSpace(x)
	default:
		return nil, mismatch(path, typ, v)
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, mismatch(path, typ, v)
	}
	if typ == "integer" {
		if f != math.Trunc(f) {
			return nil, fmt.Errorf("%s: expected integer, got %s", describe(path), text)
		}
		return json.Number(strconv.FormatFloat(f, 'f', -1, 64)), nil
	}
	if _, ok := v.(json.Number); ok {
		return v, nil
	}
	return json.Number(strconv.FormatFloat(f, 'g', -1, 64)), nil
}

func inEnum(enum []json.RawMessage, v any) bool {
	got, err := json.Marshal(v)
	if err != nil {
		return false
	}
	for _, e := range enum {
		var want bytes.Buffer
		if json.Compact(&want, e) == nil && bytes.Equal(want.Bytes(), got) {
			return true
		}
	}
	return false
}

func enumList(enum []json.RawMessage) string {
	parts := make([]string, len(enum))
	for i, e := range enum {
		parts[i] = string(bytes.TrimSpace(e))
	}
	return strings.Join(parts, ", ")
}

func mismatch(path, want string, v any) error {
	return fmt.Errorf("%s: expected %s, got %s", describe(path), want, typeName(v))
}

func describe(path string) string {
	if path == "" {
		return "arguments"
	}
	return fmt.Sprintf("property %q", path)
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case json.Number:
		return "number"
	case string:
		return "string"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}
