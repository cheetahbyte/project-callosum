//go:build darwin || linux

package runtime_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestCatalogBeyondOnePageIsDiscoveredAndCalled(t *testing.T) {
	last := mcptest.CatalogTool(mcptest.CatalogSize - 1)
	discover := `found = search_tools("` + last + `")
print(len(found), describe_tool("` + last + `")["input_schema"]["type"], len(describe_namespace(found[0]["namespace"])))
`
	for _, tc := range []struct{ name, server, call string }{
		{"attached file", "", `tools.mcp_call("` + last + `", {"text":"reached"})`},
		{"registered server", "catalog", `tools.mcp_call("catalog", "` + last + `", {"text":"reached"})`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			def, log := chatMCPDefinition(t, "catalog", mcptest.ModeCatalog)
			req := runtime.Request{Prompt: "use the catalog", MCPServerFile: def}
			list := `{"offset":%d}`
			if tc.server != "" {
				chatIntegration(t, rt, "add", def, "")
				req.MCPServerFile, req.MCPServers = "", []string{tc.server}
				list = `{"server":"catalog","offset":%d}`
			}
			var names []string
			scripted := false
			g := newScripted(t, func(n int, r wire.Request) string {
				if n == 0 {
					return calls(callBlock("page0", "mcp_list", fmt.Sprintf(list, 0)))
				}
				if scripted {
					want := fmt.Sprintf("1 object %d\nreached\n", mcptest.CatalogSize)
					if got := resultOf(r, "script"); got != want {
						t.Errorf("script = %q, want %q", got, want)
					}
					return answer("done")
				}
				var page mcp.Report
				if got := resultOf(r, fmt.Sprintf("page%d", n-1)); json.Unmarshal([]byte(got), &page) != nil || page.Status != mcp.StatusOK {
					t.Errorf("page %d = %q", n-1, got)
					return answer("bad page")
				}
				for _, tool := range page.Tools {
					names = append(names, tool.Name)
				}
				if page.NextOffset > 0 {
					return calls(callBlock(fmt.Sprintf("page%d", n), "mcp_list", fmt.Sprintf(list, page.NextOffset)))
				}
				scripted = true
				return calls(callBlock("script", "code", codeArgs(t, discover+`print(`+tc.call+`["content"])`)))
			})
			req.Model = g.model()
			res, err := rt.Run(deadline(t), req, nil)
			if err != nil || res.Outcome != inference.OutcomeCompleted || !scripted {
				t.Fatalf("run = %+v, %v", res, err)
			}
			if len(names) != mcptest.CatalogSize {
				t.Fatalf("the model saw %d tools", len(names))
			}
			for i, name := range names {
				if name != mcptest.CatalogTool(i) {
					t.Fatalf("tool %d = %q", i, name)
				}
			}
			if got := readMCPLog(t, log); strings.Count(got, "start pid=") != 1 || strings.Count(got, "call:") != 1 {
				t.Fatalf("MCP log = %q", got)
			}
		})
	}
}

func TestScriptDiscoveryReportsIncompleteAndFailedCatalogs(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
		calls      int
	}{
		{mcptest.ModeEndlessPages, "Incomplete tool discovery for mcp", 1},
		{mcptest.ModeFailedPage, "could not list its tools", 0},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			def, log := chatMCPDefinition(t, "fixture", tc.mode)
			g := newScripted(t, func(n int, req wire.Request) string {
				if n == 0 {
					return calls(callBlock("script", "code", codeArgs(t, `print(describe_tool("absent"))
tools.mcp_call("echo", {"text":"after"})`)))
				}
				if got := resultOf(req, "script"); !strings.Contains(got, tc.want) {
					t.Errorf("script = %q", got)
				}
				return answer("done")
			})
			if _, err := rt.Run(deadline(t), runtime.Request{Model: g.model(), Prompt: "look", MCPServerFile: def}, nil); err != nil {
				t.Fatal(err)
			}
			if got := readMCPLog(t, log); strings.Count(got, "call:") != tc.calls {
				t.Fatalf("MCP log = %q", got)
			}
		})
	}
}

func TestIntegrationCheckReturnsEveryToolAndReportsACutCatalog(t *testing.T) {
	for _, tc := range []struct {
		mode       string
		tools      int
		incomplete bool
	}{{mcptest.ModeCatalog, mcptest.CatalogSize, false}, {mcptest.ModeManyTools, 256, true}} {
		t.Run(tc.mode, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			def, _ := chatMCPDefinition(t, "catalog", tc.mode)
			chatIntegration(t, rt, "add", def, "")
			view := chatIntegration(t, rt, "test", "catalog", "")
			if len(view.Tools) != tc.tools || view.ToolsIncomplete != tc.incomplete {
				t.Fatalf("check listed %d tools, incomplete %t", len(view.Tools), view.ToolsIncomplete)
			}
		})
	}
}
