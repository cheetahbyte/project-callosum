package inference

import "github.com/cheetahbyte/project-callosum/internal/codemode"

func codeCatalog(s runInput) (toolset, []codemode.Tool) {
	offered := nestedTools
	if s.mcp != nil {
		offered = withMCP(offered, s.mcp)
	}
	tools := make([]codemode.Tool, 0, len(offered.specs))
	for _, spec := range offered.specs {
		tool := codemode.Tool{Name: spec.Name, Description: spec.Description, Schema: spec.Schema}
		fields := toolFields[spec.Name]
		if offered.namedMCP && isMCP(spec.Name) {
			fields = namedMCPFields[spec.Name]
		}
		for _, field := range fields {
			tool.Params = append(tool.Params, field.name)
		}
		tools = append(tools, tool)
	}
	return offered, tools
}
