package inference

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

type scriptServer struct{ calls []string }

func (s *scriptServer) Handle(_ context.Context, name string, args json.RawMessage) (string, error) {
	s.calls = append(s.calls, name+" "+string(args))
	if name == "mcp_list" {
		return `{"status":"ok","tools":[{"name":"echo","description":"repeat data"}]}`, nil
	}
	return `{"status":"ok","tool":"echo","content":"sent"}`, nil
}
func TestCodeDiscoversAttachedTools(t *testing.T) {
	script := `print("read" in ALL_TOOLS, "code" in ALL_TOOLS)
print(describe_tool("read")["input_schema"]["required"])
print(search_tools("echo",namespace="mcp")[0]["name"])
print(tools.mcp_call({"tool":"echo","arguments":{"items":[1,True,None]}})["content"])`
	f := newFixture(t, scripted(toolReply("", codeCall("c1", script)), reply("ok", soma.StopEnd, nil)))
	ctx, _ := deadlineCtx(t, 5*time.Second)
	server := &scriptServer{}
	res, err := RunEphemeral(ctx, f.config(), "go", nil, Tools{Call: (&handler{}).call, MCP: server})
	if err != nil {
		t.Fatal(err)
	}
	m := sentResult(t, f, 1, "c1")
	if m.IsError || m.Text() != "True False\n[\"path\"]\necho\nsent\n" || res.NestedCalls != 2 || len(server.calls) != 2 || server.calls[1] != `mcp_call {"tool":"echo","arguments":{"items":[1,true,null]}}` {
		t.Fatalf("result %q calls %v", m.Text(), server.calls)
	}
}
