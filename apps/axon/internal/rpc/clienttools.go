package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/guest"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/tools"
	"github.com/cheetahbyte/axon/internal/trace"
)

// clientToolset is what set_tools selected for the following model
// requests: built-in tools by name and the client's own tools.
type clientToolset struct {
	builtins []string
	tools    []core.Tool
}

// hostTools is app.Options.HostTools: the agent reads it before each model
// request, so a replacement reaches the next request, even within a run.
func (d *driver) hostTools() ([]string, []core.Tool) {
	if s := d.toolset.Load(); s != nil {
		return s.builtins, s.tools
	}
	return []string{"context_recall"}, nil
}

type toolDeclaration struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
	ReadOnly    bool            `json:"read_only"`
}

// Provider APIs accept tool names of this form; codemode needs no mapping.
// The mcp__ prefix stays reserved for MCP tools.
var toolName = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`) })

func (d *driver) setTools(raw json.RawMessage) (interface{}, *protocolError) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	var p struct {
		Builtins []string          `json:"builtins"`
		Tools    []toolDeclaration `json:"tools"`
	}
	if err := params(raw, &p); err != nil {
		return nil, err
	}
	if d.host == nil {
		return nil, invalidParams("Tools require a host session.")
	}
	seen := map[string]bool{}
	set := &clientToolset{}
	for _, name := range p.Builtins {
		if seen[name] {
			return nil, invalidParams("Built-ins must be distinct.")
		}
		seen[name] = true
		if slices.Contains(app.HostBuiltins, name) {
			set.builtins = append(set.builtins, name)
			continue
		}
		if !slices.Contains(guest.Names, name) {
			return nil, invalidParams(fmt.Sprintf("Built-ins must name %v, or with a guest %v.", app.HostBuiltins, guest.Names))
		}
		if d.guest == nil {
			return nil, invalidParams(fmt.Sprintf("Built-in %s runs only in a guest workspace: start the session with config.guest.", name))
		}
		t, _ := d.guest.Tool(name)
		set.tools = append(set.tools, t)
	}
	for _, t := range p.Tools {
		_, registered := tools.Get(t.Name)
		if !toolName().MatchString(t.Name) || strings.HasPrefix(t.Name, "mcp__") || seen[t.Name] || registered || slices.Contains(app.HostBuiltins, t.Name) {
			return nil, invalidParams(fmt.Sprintf("Tool name %q must match %s without the mcp__ prefix, be unique, and not name a built-in tool.", t.Name, toolName()))
		}
		seen[t.Name] = true
		if len(t.Description) > maxText {
			return nil, invalidParams(fmt.Sprintf("The description of tool %s may not exceed 1 MiB.", t.Name))
		}
		if err := tools.CheckSchema(t.Parameters); err != nil {
			return nil, invalidParams(fmt.Sprintf("Tool %s: %v.", t.Name, err))
		}
		ct := &clientTool{d: d, spec: core.ToolSpec{Name: t.Name, Description: t.Description, Schema: t.Parameters}}
		if t.ReadOnly {
			set.tools = append(set.tools, ct)
		} else {
			set.tools = append(set.tools, writingClientTool{ct})
		}
	}
	d.toolset.Store(set)
	return struct{}{}, nil
}

// clientTool forwards a call to the client and waits for its result.
type clientTool struct {
	d    *driver
	spec core.ToolSpec
}

func (t *clientTool) Spec() core.ToolSpec { return t.spec }

func (t *clientTool) Run(ctx context.Context, _ core.ToolEnv, args json.RawMessage) core.ToolResult {
	return t.d.callClient(ctx, t.spec.Name, args)
}

// writingClientTool is a client tool that may change state: read-only mode
// refuses it. It reserves no file.
type writingClientTool struct{ *clientTool }

func (writingClientTool) WritesFile(core.ToolEnv, json.RawMessage) string { return "" }

type clientCall struct {
	id, operationID string
	ctx             context.Context // the call's; done once it is cancelled
	result          chan core.ToolResult
}

// openCall returns the outstanding, uncancelled call id of operation op, or
// nil. The caller holds d.mu.
func (d *driver) openCall(id, op string) *clientCall {
	if c := d.calls[id]; c != nil && c.operationID == op && c.ctx.Err() == nil {
		return c
	}
	return nil
}

type clientToolCall struct {
	Type        string          `json:"type"`
	OperationID string          `json:"operation_id"`
	ID          string          `json:"id"`
	CallID      string          `json:"call_id"`
	Name        string          `json:"name"`
	Arguments   json.RawMessage `json:"arguments"`
}

type clientToolCancelled struct {
	Type        string `json:"type"`
	OperationID string `json:"operation_id"`
	ID          string `json:"id"`
}

func (d *driver) callClient(ctx context.Context, name string, args json.RawMessage) core.ToolResult {
	aborted := core.ErrorResult(session.AbortedText)
	d.mu.Lock()
	if ctx.Err() != nil || d.active == nil {
		d.mu.Unlock()
		return aborted
	}
	// Random, so that IDs differ across child processes of one client.
	c := &clientCall{id: trace.NewTraceID(), operationID: d.active.id, ctx: ctx, result: make(chan core.ToolResult, 1)}
	if !d.publish(clientToolCall{"client_tool_call", c.operationID, c.id, core.CallID(ctx), name, args}) {
		d.mu.Unlock()
		return aborted
	}
	if d.calls == nil {
		d.calls = map[string]*clientCall{}
	}
	d.calls[c.id] = c
	d.mu.Unlock()

	select {
	case r := <-c.result:
		return r
	case <-ctx.Done():
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.calls[c.id] == nil {
		// The result was accepted before the cancellation.
		return <-c.result
	}
	delete(d.calls, c.id)
	d.publish(clientToolCancelled{"client_tool_cancelled", c.operationID, c.id})
	return aborted
}

type resultBlock struct {
	Type string  `json:"type"`
	Text *string `json:"text,omitempty"`
	Name string  `json:"name,omitempty"`
	Data string  `json:"data,omitempty"`
}

// clientToolResult delivers the client's result for an outstanding call. It
// replies itself, before the tool's end event.
func (d *driver) clientToolResult(r request) *protocolError {
	var p struct {
		OperationID string        `json:"operation_id"`
		ID          string        `json:"id"`
		Content     []resultBlock `json:"content"`
		IsError     bool          `json:"is_error,omitempty"`
	}
	if err := params(r.Params, &p); err != nil {
		return err
	}
	stale := problem("stale_tool_call", "No uncancelled call with this id is outstanding in this operation.")
	d.mu.Lock()
	open := d.openCall(p.ID, p.OperationID) != nil
	d.mu.Unlock()
	if !open {
		return stale
	}
	var images []imageParams
	size := 0
	for _, b := range p.Content {
		switch {
		case b.Type == "text" && b.Text != nil && b.Name == "" && b.Data == "":
			size += len(*b.Text)
		case b.Type == "image" && b.Text == nil:
			images = append(images, imageParams{b.Name, b.Data})
		default:
			return invalidParams("Each content block is text with text, or image with name and data.")
		}
	}
	if size > maxText {
		return invalidParams("Result text may not exceed 1 MiB.")
	}
	decoded, err := inputImages(images)
	if err != nil {
		return invalidParams(err.Error())
	}
	stored, err := attach.Store(d.sess.Log.Blobs(), decoded)
	if err != nil {
		return problem("operation_failed", err.Error())
	}
	result := core.ToolResult{Blocks: make([]core.Block, 0, len(p.Content)), IsError: p.IsError}
	for _, b := range p.Content {
		if b.Type == "text" {
			result.Blocks = append(result.Blocks, core.Block{Type: core.BlockText, Text: *b.Text})
		} else {
			result.Blocks, stored = append(result.Blocks, stored[0]), stored[1:]
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	// Checked again: an abort may have come in while the images were stored.
	c := d.openCall(p.ID, p.OperationID)
	if c == nil {
		return stale
	}
	if d.replyLocked(r.ID, struct{}{}, nil) {
		delete(d.calls, p.ID)
		c.result <- result
	}
	return nil
}
