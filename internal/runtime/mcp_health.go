package runtime

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
)

const (
	MCPConfigured = "configured"
	MCPUnusable   = "unusable"
)

type ConfiguredMCPView struct {
	Version  int                   `json:"version"`
	Servers  []ConfiguredMCPServer `json:"servers"`
	Problems []string              `json:"problems"`
}

type ConfiguredMCPServer struct {
	Name      string `json:"name"`
	Transport string `json:"transport,omitempty"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
}

type MCPProbeView struct {
	Version    int       `json:"version"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Reason     string    `json:"reason,omitempty"`
	Tools      []string  `json:"tools"`
	Incomplete bool      `json:"incomplete,omitempty"`
	CheckedAt  time.Time `json:"checked_at"`
}

func (rt *Runtime) ConfiguredMCP(ctx context.Context, axonHome string) (ConfiguredMCPView, error) {
	defs, problems, err := rt.configuredMCP(ctx, axonHome)
	if err != nil {
		return ConfiguredMCPView{}, err
	}
	view := ConfiguredMCPView{Version: ReadVersion, Servers: make([]ConfiguredMCPServer, len(defs)), Problems: append([]string{}, problems...)}
	for i, def := range defs {
		server := ConfiguredMCPServer{Name: def.Name, State: MCPConfigured}
		switch {
		case def.Unavailable != "":
			server.State, server.Reason = MCPUnusable, def.Unavailable
		case def.URL != "":
			server.Transport = "http"
		default:
			server.Transport = "stdio"
		}
		view.Servers[i] = server
	}
	return view, nil
}

func (rt *Runtime) ProbeMCP(ctx context.Context, name, axonHome string) (MCPProbeView, error) {
	defs, problems, err := rt.configuredMCP(ctx, axonHome)
	if err != nil {
		return MCPProbeView{}, err
	}
	for _, def := range defs {
		if def.Name != name {
			continue
		}
		result, err := mcp.Probe(ctx, def)
		if err != nil {
			return MCPProbeView{}, err
		}
		return MCPProbeView{
			Version: ReadVersion, Name: name, Status: string(result.Status), Reason: result.Reason,
			Tools: result.Tools, Incomplete: result.Incomplete, CheckedAt: result.CheckedAt,
		}, nil
	}
	message := "no enabled MCP server with that name is configured; nothing was started"
	if len(problems) > 0 {
		message += "; " + problems[0]
	}
	return MCPProbeView{}, &inference.InputError{Field: "mcp", Message: message}
}

func (rt *Runtime) configuredMCP(ctx context.Context, axonHome string) ([]mcp.Definition, []string, error) {
	if axonHome != "" {
		if !filepath.IsAbs(axonHome) {
			return nil, nil, &inference.InputError{Field: "mcp", Message: "the Axon home must be an absolute path; nothing was started"}
		}
		workspace, err := rt.canonicalWorkspace()
		if err != nil {
			return nil, nil, err
		}
		defs, problems := mcp.LoadAxon(axonHome, workspace)
		return defs, problems, ctx.Err()
	}
	store, workspace, err := rt.openIntegrationStore(ctx)
	if errors.Is(err, errIntegrationStorage) {
		return nil, nil, &inference.InputError{Field: "mcp", Message: err.Error()}
	}
	if err != nil {
		return nil, nil, err
	}
	entries, err := store.MCPIntegrations(ctx)
	_ = store.Close()
	if err != nil {
		return nil, nil, err
	}
	defs := make([]mcp.Definition, len(entries))
	for i, entry := range entries {
		defs[i] = registeredMCP(entry, workspace)
	}
	return defs, nil, nil
}

func registeredMCP(entry history.MCPIntegration, workspace string) mcp.Definition {
	def, err := pinnedIntegrationDefinition(entry, workspace)
	if err == nil {
		return def
	}
	reason := err.Error()
	if refused, ok := errors.AsType[*mcp.DefinitionError](err); ok {
		reason = refused.Reason
	}
	return mcp.Definition{Name: entry.Name, Unavailable: reason}
}
