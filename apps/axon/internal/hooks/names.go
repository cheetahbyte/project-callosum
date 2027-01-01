package hooks

import (
	"encoding/json"
	"reflect"

	"github.com/cheetahbyte/axon/internal/tools"
)

var claudeNames = map[string]string{
	"bash":              "Bash",
	"task_stop":         "TaskStop",
	"read":              "Read",
	"image":             "Read",
	"write":             "Write",
	"edit":              "Edit",
	"grep":              "Grep",
	"find":              "Glob",
	"multi_grep":        "Grep",
	"fetch_content":     "WebFetch",
	"web_search":        "WebSearch",
	"ask_user_question": "AskUserQuestion",
}

// ToClaude gives the name hooks see for a tool and its input with Claude
// Code's fields added next to axon's own.
func ToClaude(name string, args json.RawMessage, cwd string) (claudeName string, input map[string]any) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	claudeName = name
	if n, ok := claudeNames[name]; ok {
		claudeName = n
	}
	if json.Unmarshal(args, &input) != nil || input == nil {
		input = map[string]any{}
	}
	switch name {
	case "image", "read", "write", "edit":
		path, ok := input["path"].(string)
		if !ok {
			break
		}
		input["file_path"] = tools.ResolvePath(cwd, path)
		if name != "edit" {
			break
		}
		if edits, ok := input["edits"].([]any); ok && len(edits) > 0 {
			if first, ok := edits[0].(map[string]any); ok {
				input["old_string"] = first["oldText"]
				input["new_string"] = first["newText"]
			}
		}
	case "grep":
		if v, ok := input["ignoreCase"].(bool); ok {
			input["-i"] = v
		}
	case "fetch_content":
		if _, ok := input["url"]; !ok {
			if urls, ok := input["urls"].([]any); ok && len(urls) > 0 {
				input["url"] = urls[0]
			}
		}
	case "web_search":
		if queries, ok := input["queries"].([]any); ok && len(queries) > 0 {
			input["query"] = queries[0]
		}
	}
	return claudeName, input
}

// FromClaude turns a hook's updatedInput back into arguments for the tool
// name called with args. A field ToClaude added is translated back only when
// the hook changed it or added it itself; one it echoed unchanged is dropped,
// so a change the hook made to axon's own field is kept.
func FromClaude(name string, args json.RawMessage, cwd string, updated map[string]any) (json.RawMessage, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var own map[string]any
	_ = json.Unmarshal(args, &own)
	_, sent := ToClaude(name, args, cwd)
	input := make(map[string]any, len(updated))
	for k, v := range updated {
		input[k] = v
	}
	// take removes an added field from input and returns it when the hook changed it.
	take := func(k string) (any, bool) {
		if _, ok := own[k]; ok {
			return nil, false
		}
		v, ok := input[k]
		delete(input, k)
		if !ok {
			return nil, false
		}
		if s, wasSent := sent[k]; wasSent && reflect.DeepEqual(s, v) {
			return nil, false
		}
		return v, true
	}
	switch name {
	case "image", "read", "write", "edit":
		if path, ok := take("file_path"); ok {
			input["path"] = path
		}
		oldText, hasOld := take("old_string")
		newText, hasNew := take("new_string")
		if name != "edit" || !hasOld && !hasNew {
			break
		}
		edits, _ := input["edits"].([]any)
		first := map[string]any{}
		if len(edits) > 0 {
			if m, ok := edits[0].(map[string]any); ok {
				for k, v := range m {
					first[k] = v
				}
			}
		}
		if hasOld {
			first["oldText"] = oldText
		}
		if hasNew {
			first["newText"] = newText
		}
		if len(edits) > 0 {
			edits = append([]any{first}, edits[1:]...)
		} else {
			edits = []any{first}
		}
		input["edits"] = edits
	case "grep":
		if v, ok := take("-i"); ok {
			input["ignoreCase"] = v
		}
	case "fetch_content":
		url, ok := take("url")
		if !ok {
			break
		}
		if urls, isList := input["urls"].([]any); isList && len(urls) > 0 {
			input["urls"] = append([]any{url}, urls[1:]...)
		} else {
			input["url"] = url
		}
	case "web_search":
		query, ok := take("query")
		if !ok {
			break
		}
		if queries, isList := input["queries"].([]any); isList && len(queries) > 0 {
			input["queries"] = append([]any{query}, queries[1:]...)
		} else {
			input["queries"] = []any{query}
		}
	}
	return json.Marshal(input)
}
