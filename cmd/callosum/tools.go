package main

import (
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// This file renders what the runtime reports about Code Mode and MCP. It decides
// nothing: the runtime offers the tools and owns their limits.

// toolDetail is the part of a tool progress line that only some tools
// have: the code operation a call made by its script ran under.
func toolDetail(tool inference.ToolInfo) string {
	if tool.ParentID != "" {
		return " parent=" + tool.ParentID
	}
	if tool.MCPStatus != "" {
		status := " mcp_status=" + tool.MCPStatus
		if tool.MCPTool != "" {
			status += " mcp_tool=" + tool.MCPTool
		}
		return status
	}
	return ""
}

// nestedReport is the part of a run report that only runs with code
// scripts have.
func nestedReport(r inference.Result) string {
	if r.NestedCalls > 0 {
		return fmt.Sprintf(" nested_calls=%d", r.NestedCalls)
	}
	return ""
}

// operationDetail is the part of a saved operation line that only some
// operations have.
func operationDetail(o *runtime.OperationRecord) string {
	if o.Parent != "" {
		return " parent=" + o.Parent
	}
	return ""
}
