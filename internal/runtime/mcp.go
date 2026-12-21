package runtime

import (
	"context"
	"path/filepath"
	goruntime "runtime"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
)

// MCPAttachment identifies a validated definition without its path or contents.
// The server has not started yet.
type MCPAttachment struct {
	Name, SHA256 string
}

// attachMCP validates only the file the caller explicitly named. The caller
// owns closing the returned client; only inference may start its process.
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

// attachDurableMCP resolves assistant assignments only for an explicitly
// marked, tool-capable chat turn. The ordinary file attachment is unchanged.
func (rt *Runtime) attachDurableMCP(ctx context.Context, req Request, withTools bool, emit func(Event)) (turnMCP, error) {
	if req.MCPServerFile != "" {
		client, err := rt.attachMCP(req.MCPServerFile, emit)
		if err != nil {
			return nil, err
		}
		return client, nil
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

func emitMCPAttachment(def mcp.Definition, emit func(Event)) {
	emit(Event{Kind: EventMCPAttached, MCP: &MCPAttachment{Name: def.Name, SHA256: def.SHA256}})
}
