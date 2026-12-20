package runtime

import (
	"path/filepath"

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
	emit(Event{Kind: EventMCPAttached, MCP: &MCPAttachment{Name: def.Name, SHA256: def.SHA256}})
	return mcp.New(def), nil
}
