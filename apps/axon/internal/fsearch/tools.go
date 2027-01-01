package fsearch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/mcp"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/tools/truncate"
)

// names maps fsearch's tool names to the names the model sees; grep and find
// keep axon's, so that hooks, agent definitions, and permissions still match.
var names = map[string]string{"grep": "grep", "find_files": "find", "multi_grep": "multi_grep"}

const patternsGuidance = "For literal OR search (such as several spellings), use grep with patterns instead of query; put file filters in constraints, and do not escape the patterns."

// Guidance is fsearch's usage text, with its tool names as the model sees them.
func (c *Client) Guidance() string {
	guide := rename(c.guide)
	if c.multiGrep() == nil {
		return guide
	}
	lines := strings.Split(guide, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "- multi_grep:") {
			lines[i] = "- " + patternsGuidance
		}
	}
	return strings.Join(lines, "\n")
}

func rename(s string) string { return strings.ReplaceAll(s, "find_files", "find") }

func (c *Client) multiGrep() *mcp.ToolInfo {
	for i := range c.tools {
		if c.tools[i].Name == "multi_grep" {
			return &c.tools[i]
		}
	}
	return nil
}

// Tools exposes the indexed replacements for grep and find, and keeps
// multi_grep separately callable even when grep also accepts patterns.
func (c *Client) Tools() []core.Tool {
	multi := c.multiGrep()
	var out []core.Tool
	for _, t := range c.tools {
		name, ok := names[t.Name]
		if !ok {
			continue
		}
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		desc := rename(t.Description)
		patterns := name == "grep" && multi != nil
		if name == "grep" {
			schema = grepSchema(schema, multi)
			desc += " For Go function or method declarations, set go_function and pass the bare name as query."
		}
		if patterns {
			desc += " " + patternsGuidance + " Regex applies only to query."
		}
		out = append(out, searchTool{c: c, remote: t.Name, patterns: patterns, spec: core.ToolSpec{Name: name, Description: desc, Schema: schema}})
	}
	return out
}

func grepSchema(grep json.RawMessage, multi *mcp.ToolInfo) json.RawMessage {
	type fields = map[string]json.RawMessage
	var schema fields
	if json.Unmarshal(grep, &schema) != nil || schema == nil {
		return grep
	}
	props := fields{}
	_ = json.Unmarshal(schema["properties"], &props)
	if props == nil {
		props = fields{}
	}
	props["go_function"] = json.RawMessage(`{"type":"boolean","description":"Match Go function and method declarations by exact name, without filters or regex."}`)
	if multi == nil {
		schema["properties"], _ = json.Marshal(props)
		out, _ := json.Marshal(schema)
		return out
	}
	var other struct{ Properties fields }
	_ = json.Unmarshal(multi.InputSchema, &other)
	for name, fallback := range map[string]string{
		"patterns":    `{"type":"array","items":{"type":"string"},"description":"Literal patterns, any of which may match."}`,
		"constraints": `{"type":"string","description":"File filters, such as *.go or src/; with query they are put in front of it."}`,
	} {
		props[name] = other.Properties[name]
		if len(props[name]) == 0 {
			props[name] = json.RawMessage(fallback)
		}
	}
	schema["properties"], _ = json.Marshal(props)
	// Keep a plain object schema for providers that disallow top-level unions.
	// The adapter checks the choice of search mode before forwarding the call.
	var required []string
	_ = json.Unmarshal(schema["required"], &required)
	required = slices.DeleteFunc(required, func(name string) bool { return name == "query" })
	if len(required) == 0 {
		delete(schema, "required")
	} else {
		schema["required"], _ = json.Marshal(required)
	}
	out, _ := json.Marshal(schema)
	return out
}

type searchTool struct {
	c        *Client
	remote   string
	patterns bool
	spec     core.ToolSpec
}

func (t searchTool) Spec() core.ToolSpec { return t.spec }

func (t searchTool) Run(ctx context.Context, env core.ToolEnv, raw json.RawMessage) core.ToolResult {
	remote, body, err := t.request(env.Cwd, raw)
	if err != nil {
		return core.ErrorResult("Invalid arguments: " + err.Error())
	}
	res, err := t.c.Call(ctx, remote, body)
	if err != nil {
		return core.ErrorResult(failure(err))
	}
	out := text(res)
	if res.IsError {
		return core.ErrorResult(out)
	}
	if out == "" {
		out = "(no output)"
	}
	return limited(out)
}

func (t searchTool) request(cwd string, raw json.RawMessage) (string, json.RawMessage, error) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	args := map[string]json.RawMessage{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &args); err != nil {
			return "", nil, err
		}
	}
	remote := t.remote
	if t.patterns {
		_, patterns := args["patterns"]
		_, query := args["query"]
		_, constraints := args["constraints"]
		switch {
		case patterns && query:
			return "", nil, errors.New("use either query or patterns, not both")
		case patterns:
			remote = "multi_grep"
		case constraints:
			// Inline filters prefix the query ("*.go foo"), so fold the
			// constraints in rather than failing the call.
			var c, q string
			if json.Unmarshal(args["constraints"], &c) != nil || json.Unmarshal(args["query"], &q) != nil || strings.TrimSpace(c) == "" {
				return "", nil, errors.New("constraints must be a non-empty string next to query; or put the filters in front of query, such as \"*.go foo\"")
			}
			delete(args, "constraints")
			args["query"], _ = json.Marshal(strings.TrimSpace(c) + " " + q)
		}
	}
	var path string
	if v, ok := args["path"]; ok && json.Unmarshal(v, &path) != nil {
		return "", nil, errors.New("path must be a string")
	}
	if path != "/" {
		path = scopeDir(cwd, path)
		args["path"], _ = json.Marshal(path)
	}
	if remote == "find_files" {
		var query string
		if json.Unmarshal(args["query"], &query) == nil {
			args["query"], _ = json.Marshal(fileQuery(path, query))
		}
	}
	if v, ok := args["go_function"]; ok && t.remote == "grep" {
		delete(args, "go_function")
		var enabled bool
		if json.Unmarshal(v, &enabled) != nil {
			return "", nil, errors.New("go_function must be a boolean")
		}
		if enabled {
			var name string
			if remote != "grep" || string(args["regex"]) == "true" || json.Unmarshal(args["query"], &name) != nil || !token.IsIdentifier(name) {
				return "", nil, errors.New("go_function requires a bare Go name as query, without regex or patterns")
			}
			args["query"], _ = json.Marshal(`*.go ^func\s+(\([^)]*\)\s*)?` + name + `\s*[\[(]`)
			args["regex"] = json.RawMessage("true")
		}
	}
	body, err := json.Marshal(args)
	return remote, body, err
}

// scopeDir makes a path argument absolute against cwd, so that a search
// stays in the session's directory whatever project fsearch assumes. The
// index holds real paths, so symlinks are resolved.
func scopeDir(cwd, path string) string {
	p := tools.ResolvePath(cwd, path)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}

func limited(s string) core.ToolResult {
	tr := truncate.Head(s, math.MaxInt, truncate.MaxBytes)
	if !tr.Truncated {
		return core.TextResult(s)
	}
	out := tr.Text
	if out == "" {
		cut := truncate.MaxBytes
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		out = s[:cut]
	}
	return core.TextResult(fmt.Sprintf("%s\n\n[Output truncated to %s of %s. Lower maxResults or narrow the query; pass the cursor of a result to continue with the next page.]",
		out, truncate.FormatSize(int64(len(out))), truncate.FormatSize(int64(len(s)))))
}
