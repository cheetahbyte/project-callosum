package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
)

// IntegrationsView exposes only server names, active assignments and the
// tool names from an explicit test. Definition paths and contents stay private.
type IntegrationsView struct {
	Version int                     `json:"version"`
	Servers []IntegrationServerView `json:"servers"`
	Tools   []string                `json:"tools"`
}

// IntegrationServerView identifies a registered server and its active assistant assignments.
type IntegrationServerView struct {
	Name         string   `json:"name"`
	AssistantIDs []string `json:"assistant_ids"`
}

var errIntegrationStorage = errors.New("MCP integrations require trusted data storage outside the workspace")

// Integrations manages explicit registrations for this runtime's data
// directory. Only test starts a server, and it closes it before returning.
func (rt *Runtime) Integrations(ctx context.Context, action, value, assistantID string) (IntegrationsView, error) {
	if err := integrationArguments(action, value, assistantID); err != nil {
		return IntegrationsView{}, err
	}
	entries, selected, err := rt.integrationEntries(ctx, action, value, assistantID)
	if err != nil {
		return IntegrationsView{}, err
	}
	view := IntegrationsView{Version: 1, Servers: make([]IntegrationServerView, 0, len(entries)), Tools: []string{}}
	for _, entry := range entries {
		view.Servers = append(view.Servers, IntegrationServerView{Name: entry.Name, AssistantIDs: append([]string{}, entry.AssistantIDs...)})
	}
	if action == "test" {
		view.Tools, err = discoverIntegration(ctx, selected)
		if err != nil {
			return IntegrationsView{}, err
		}
	}
	return view, nil
}

func integrationArguments(action, value, assistantID string) error {
	switch action {
	case "list":
		if value == "" && assistantID == "" {
			return nil
		}
	case "add":
		if !filepath.IsAbs(value) {
			return errors.New("the MCP definition path must be absolute")
		}
		if assistantID == "" {
			return nil
		}
	case "assign", "unassign":
		if value != "" && assistantID != "" {
			return nil
		}
	case "test", "remove":
		if value != "" && assistantID == "" {
			return nil
		}
	default:
		return errors.New("unknown integration action")
	}
	return errors.New("invalid arguments for integration action")
}

func (rt *Runtime) integrationEntries(ctx context.Context, action, value, id string) ([]history.MCPIntegration, mcp.Definition, error) {
	store, workspace, err := rt.openIntegrationStore(ctx)
	if err != nil {
		return nil, mcp.Definition{}, err
	}
	defer func() { _ = store.Close() }()
	switch action {
	case "add":
		var def mcp.Definition
		def, err = loadIntegrationDefinition(value, workspace)
		if err == nil {
			err = store.AddMCPIntegration(ctx, history.MCPIntegration{Name: def.Name, Path: value, SHA256: def.SHA256})
		}
	case "remove":
		err = store.RemoveMCPIntegration(ctx, value)
	case "assign", "unassign":
		err = store.SetMCPAssignment(ctx, value, id, action == "assign")
	}
	if err != nil {
		return nil, mcp.Definition{}, err
	}
	entries, err := store.MCPIntegrations(ctx)
	if err != nil || action != "test" {
		return entries, mcp.Definition{}, err
	}
	for _, entry := range entries {
		if entry.Name == value {
			def, err := pinnedIntegrationDefinition(entry, workspace)
			return entries, def, err
		}
	}
	return nil, mcp.Definition{}, history.ErrMCPIntegrationNotFound
}

// assignedMCP resolves a fresh set for a single assistant without starting
// anything. An unsafe or changed definition refuses the entire set.
func (rt *Runtime) assignedMCP(ctx context.Context, assistantID string) ([]mcp.Definition, error) {
	store, workspace, err := rt.openIntegrationStore(ctx)
	if err != nil {
		return nil, err
	}
	entries, err := store.AssignedMCPIntegrations(ctx, assistantID)
	_ = store.Close()
	if err != nil {
		return nil, err
	}
	defs := make([]mcp.Definition, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		def, err := pinnedIntegrationDefinition(entry, workspace)
		if err != nil {
			return nil, err
		}
		defs = append(defs, def)
	}
	return defs, nil
}

func (rt *Runtime) openIntegrationStore(ctx context.Context) (*history.Store, string, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	path := rt.opt.DataDir
	switch {
	case path == "":
		return nil, "", ErrNoDataDir
	case !filepath.IsAbs(path):
		return nil, "", ErrDataDirRelative
	}
	workspace, err := rt.canonicalWorkspace()
	if err != nil {
		return nil, "", err
	}
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return nil, "", ErrWorkspaceUnresolved
	}
	dir, err := integrationDataDir(path, info)
	if err != nil {
		return nil, "", err
	}
	// History pins the configured memory path, including Darwin's /var alias.
	// Resolve the database for trust checks without changing that identity.
	memoryDir := rt.opt.MemoryDir
	if memoryDir == "" {
		memoryDir = filepath.Join(path, "memory")
	}
	store, err := history.OpenWithMemory(ctx, dir, memoryDir)
	if err != nil {
		if stopped := ctx.Err(); stopped != nil {
			return nil, "", stopped
		}
		return nil, "", errors.New("could not open the MCP integration registry")
	}
	return store, workspace, nil
}

func loadIntegrationDefinition(path, workspace string) (mcp.Definition, error) {
	if !filepath.IsAbs(path) {
		return mcp.Definition{}, errors.New("the MCP definition path must be absolute")
	}
	return mcp.LoadDefinition(path, workspace)
}

func pinnedIntegrationDefinition(entry history.MCPIntegration, workspace string) (mcp.Definition, error) {
	def, err := loadIntegrationDefinition(entry.Path, workspace)
	if err != nil {
		return mcp.Definition{}, err
	}
	if def.SHA256 != entry.SHA256 || def.Name != entry.Name {
		return mcp.Definition{}, errors.New("the MCP definition changed; review it and remove and re-add the integration before use")
	}
	return def, nil
}

func discoverIntegration(ctx context.Context, def mcp.Definition) ([]string, error) {
	client := mcp.New(def)
	defer client.Close()
	result, err := client.Handle(ctx, mcp.ToolList, nil)
	if stopped := ctx.Err(); stopped != nil {
		return nil, stopped
	}
	var report mcp.Report
	if err != nil || json.Unmarshal([]byte(result), &report) != nil {
		return nil, errors.New("could not discover MCP tools")
	}
	if report.Status != mcp.StatusOK {
		// tools/list failures use client-written, payload-free messages.
		return nil, errors.New(report.Message)
	}
	tools := make([]string, 0, len(report.Tools))
	for _, tool := range report.Tools {
		tools = append(tools, tool.Name)
	}
	return tools, nil
}
