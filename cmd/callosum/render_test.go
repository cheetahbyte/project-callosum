package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestNoticeMCPUnavailable(t *testing.T) {
	var out strings.Builder
	notice(&out, runtime.Event{Kind: runtime.EventMCPUnavailable, MCP: &runtime.MCPAttachment{Name: "example"}, Reason: "invalid definition"})
	if out.String() != "mcp_server=example state=unavailable reason=invalid definition\n" {
		t.Fatalf("notice: %q", out.String())
	}
}
