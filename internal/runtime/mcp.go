package runtime

import (
	"context"
	"path/filepath"
	goruntime "runtime"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
)

type MCPAttachment struct {
	Name, SHA256 string
}

func (rt *Runtime) attachMCP(path string, emit func(Event)) (*mcp.Client, error) {
	if path == "" {
		return nil, nil
	}
	if !filepath.IsAbs(path) {
		return nil, &inference.InputError{Field: "mcp", Message: "the MCP definition path must be absolute; nothing was started or sent"}
	}
	workspace, err := rt.canonicalWorkspace()
	if err != nil {
		return nil, err
	}
	def, err := mcp.LoadDefinition(path, workspace)
	if err != nil {
		return nil, &inference.InputError{Field: "mcp", Message: err.Error() + "; nothing was started or sent"}
	}
	emitMCPAttachment(def, emit)
	return mcp.New(def), nil
}

type turnMCP interface {
	inference.MCPServer
	Close()
}

func (rt *Runtime) attachDurableMCP(ctx context.Context, req Request, withTools bool, emit func(Event)) (turnMCP, error) {
	if req.MCPServerFile != "" {
		client, err := rt.attachMCP(req.MCPServerFile, emit)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
	if len(req.MCPServers) > 0 {
		defs, err := rt.namedMCP(ctx, req.MCPServers)
		if err != nil {
			return nil, &inference.InputError{Field: "mcp", Message: err.Error() + "; nothing was started or sent"}
		}
		for _, def := range defs {
			emitMCPAttachment(def, emit)
		}
		return mcp.NewServerSet(defs), nil
	}
	if req.AxonMCP != "" {
		return rt.attachAxonMCP(req, withTools, emit)
	}
	if !withTools || req.chatMCPAssistantID == "" || (goruntime.GOOS != "darwin" && goruntime.GOOS != "linux") {
		return nil, nil
	}
	defs, err := rt.assignedMCP(ctx, req.chatMCPAssistantID)
	if err != nil || len(defs) == 0 {
		return nil, err
	}
	for _, def := range defs {
		emitMCPAttachment(def, emit)
	}
	return mcp.NewServerSet(defs), nil
}

func (rt *Runtime) attachAxonMCP(req Request, withTools bool, emit func(Event)) (turnMCP, error) {
	unavailable := func(name, reason string) {
		emit(Event{Kind: EventMCPUnavailable, MCP: &MCPAttachment{Name: name}, Reason: reason})
	}
	if req.sessionRemoteOnly {
		unavailable("", "Axon's MCP servers are used only by conversations that work on this computer")
		return nil, nil
	}
	if !withTools {
		return nil, nil
	}
	workspace, err := rt.canonicalWorkspace()
	if err != nil {
		return nil, err
	}
	defs, problems := mcp.LoadAxon(req.AxonMCP, workspace)
	for _, problem := range problems {
		unavailable("", problem)
	}
	for _, def := range defs {
		if def.Unavailable != "" {
			unavailable(def.Name, def.Unavailable)
			continue
		}
		emitMCPAttachment(def, emit)
	}
	if len(defs) == 0 {
		return nil, nil
	}
	return mcp.NewServerSet(defs), nil
}

func emitMCPAttachment(def mcp.Definition, emit func(Event)) {
	emit(Event{Kind: EventMCPAttached, MCP: &MCPAttachment{Name: def.Name, SHA256: def.SHA256}})
}
