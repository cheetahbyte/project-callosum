package main

import "context"

var _ footerReader = (*callosumSession)(nil)

func (s *callosumSession) FooterCounts(ctx context.Context) footerCounts {
	s.mu.Lock()
	id, counts := s.state.SessionID, footerCounts{mcpServers: s.state.MCPEnabled}
	s.mu.Unlock()
	if id == "" {
		return counts
	}
	if usage, err := s.c.ContextUsage(ctx, id); err == nil && usage.LastRequest != nil {
		last := usage.LastRequest
		counts.contextTokens = int(last.Input + last.CacheRead + last.CacheWrite)
	}
	return counts
}

func (s *callosumSession) setMCPServers(r *callosumRun) {
	n := len(r.attachedMCP)
	if r.missedEvents {
		n = 0
	}
	s.mu.Lock()
	s.state.MCPEnabled = n
	s.mu.Unlock()
}
