package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/cheetahbyte/project-callosum/client"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/mcp"
)

func (s *callosumSession) useAxonMCP(home string) {
	home, err := filepath.Abs(home)
	if err != nil {
		s.mcpUnavailable("", "the Axon home cannot be resolved")
		return
	}
	if s.c.Host().AxonMCP {
		s.axonHome = home
		return
	}
	if servers, _ := mcp.LoadConfig(home); len(servers) > 0 {
		s.mcpUnavailable("", "the running Callosum host is too old to use Axon's MCP servers; update callosum and restart its host")
	}
}

func (s *callosumSession) mcpUnavailable(name, reason string) {
	text := "MCP: " + reason
	if name != "" {
		text = fmt.Sprintf("MCP server %q is unavailable: %s", name, reason)
	}
	s.mu.Lock()
	known := s.mcpNotes[text]
	if s.mcpNotes == nil {
		s.mcpNotes = map[string]bool{}
	}
	s.mcpNotes[text] = true
	s.mu.Unlock()
	if !known {
		s.send(callosumEvent(core.Event{Kind: core.EvNotice, Text: text}))
	}
}

var _ mcpProber = (*callosumSession)(nil)

func (s *callosumSession) ConfiguredMCP(ctx context.Context) (client.ConfiguredMCP, error) {
	if err := s.mcpHealth(); err != nil {
		return client.ConfiguredMCP{}, err
	}
	return s.c.ConfiguredMCP(ctx, s.axonHome)
}

func (s *callosumSession) ProbeMCP(ctx context.Context, name string) (client.MCPProbe, error) {
	if err := s.mcpHealth(); err != nil {
		return client.MCPProbe{}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	return s.c.ProbeMCP(ctx, name, s.axonHome)
}

func (s *callosumSession) mcpHealth() error {
	if !s.c.Host().MCPHealth {
		return errors.New("the running Callosum host is too old to list or probe MCP servers; update callosum and restart its host")
	}
	if s.axonHome == "" {
		return errors.New("this session has no Axon home to read MCP servers from")
	}
	return nil
}
