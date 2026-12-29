package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
)

// ServerSet routes one turn's assigned servers. Each uniquely named, validated
// definition has its own lazy client, and a failure never redirects a call.
type ServerSet struct {
	servers map[string]*Client
	names   []string
}

// NewServerSet creates lazy clients for the given validated definitions.
func NewServerSet(defs []Definition) *ServerSet {
	s := &ServerSet{servers: make(map[string]*Client, len(defs))}
	for _, def := range defs {
		s.servers[def.Name] = New(def)
	}
	for name := range s.servers {
		s.names = append(s.names, name)
	}
	slices.Sort(s.names)
	return s
}

// Close stops every client, including those started only for discovery.
func (s *ServerSet) Close() {
	for _, name := range s.names {
		s.servers[name].Close()
	}
}

// Handle lists assigned names without launching anything, or dispatches to one
// named client. It never uses the discovered tool list to authorize a call.
func (s *ServerSet) Handle(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if name != ToolList && name != ToolCall {
		return "", errors.New("mcp: not an MCP tool")
	}
	var input struct {
		Server string `json:"server"`
		Offset *int64 `json:"offset"`
	}
	if json.Unmarshal(args, &input) != nil {
		return refusedRoute("invalid MCP arguments; nothing was sent")
	}
	if name == ToolList && input.Server == "" {
		var offset int64
		if input.Offset != nil {
			offset = *input.Offset
		}
		return s.listNames(offset)
	}
	if input.Offset != nil {
		return refusedRoute("offset applies only to listing server names; nothing was sent")
	}
	client := s.servers[input.Server]
	if client == nil {
		return refusedRoute("select a server assigned to this chat; nothing was sent")
	}
	// The client handles only its own tool and arguments fields; the server
	// selector is not part of the call sent to the server.
	return client.Handle(ctx, name, args)
}

func (s *ServerSet) listNames(offset int64) (string, error) {
	if offset < 0 {
		return refusedRoute("offset must not be negative; nothing was sent")
	}
	const pageSize = 256
	start := int(min(offset, int64(len(s.names))))
	end := start + min(pageSize, len(s.names)-start)
	result := struct {
		Status     string   `json:"status"`
		Servers    []string `json:"servers"`
		NextOffset int      `json:"next_offset,omitempty"`
	}{Status: StatusOK, Servers: s.names[start:end]}
	if end < len(s.names) {
		result.NextOffset = end
	}
	b, err := json.Marshal(result)
	return string(b), err
}

func refusedRoute(message string) (string, error) {
	b, err := json.Marshal(Report{Status: StatusRefused, Message: message})
	return string(b), err
}
