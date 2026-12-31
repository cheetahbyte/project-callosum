//go:build unix

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func init() { mcptest.Main() }

func mcpDefinition(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path, log := filepath.Join(dir, "server.json"), filepath.Join(dir, "server.log")
	data, err := json.Marshal(map[string]any{
		"name": "fixture", "command": []string{os.Args[0]}, "cwd": dir,
		"env": map[string]string{mcptest.ModeEnv: mcptest.ModeDefault, mcptest.LogEnv: log},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, log
}

func readMCPLog(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path) //nolint:gosec // Test-owned fixture log.
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

func awaitMCPCall(t *testing.T, log, name string) {
	t.Helper()
	for until := time.Now().Add(10 * time.Second); !strings.Contains(readMCPLog(t, log), "call:"+name); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatalf("call %s not received", name)
		}
	}
}

func TestRuntimeCombinesSkillsCodeAndExplicitMCPForOneTurn(t *testing.T) {
	h := newSkillsHost(t)
	h.put(h.home, "review", "REVIEW-FIXTURE")
	write(t, h.workspace, "check.txt", "workspace fixture")
	rt := h.rt
	def, log := mcpDefinition(t)
	g := newScripted(t, func(n int, req wire.Request) string {
		names := toolNames(req)
		if !slices.Contains(names, "code") || slices.Contains(names, "mcp_call") != (n < 2) || slices.Contains(names, "mcp_list") != (n < 2) {
			t.Errorf("request %d offers %v", n, names)
		}
		if strings.Contains(req.System, "REVIEW-FIXTURE") != (n < 2) {
			t.Errorf("request %d has unexpected skill context: %q", n, req.System)
		}
		if n == 0 {
			return calls(
				callBlock("code", "code", codeArgs(t, `print(tools.read("check.txt")["content"])`)),
				callBlock("list", "mcp_list", `{}`), callBlock("deny", "mcp_call", `{"tool":"denied"}`),
				callBlock("ok", "mcp_call", `{"tool":"record","arguments":{"note":"once"}}`),
			)
		}
		if n == 1 {
			for id, want := range map[string]string{"code": "workspace fixture", "list": "echo", "deny": `"status":"tool_error"`, "ok": `"status":"ok"`} {
				if got := resultOf(req, id); !strings.Contains(got, want) {
					t.Errorf("%s result = %q", id, got)
				}
			}
		}
		return answer("done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Model: g.model(), Prompt: "use server", MCPServerFile: def, Skills: []string{"review"}}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.ToolCalls != 4 || res.NestedCalls != 1 {
		t.Fatalf("run = %+v, %v", res, err)
	}
	if ev := seen.of(runtime.EventMCPAttached); len(ev) != 1 || ev[0].MCP.Name != "fixture" || len(ev[0].MCP.SHA256) != 64 {
		t.Fatalf("attachment = %+v", ev)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if got := operations(rec); err != nil || !slices.Equal(got, []string{"code:allowed:ok:none", "read:allowed:ok:none", "mcp_list:allowed:ok:untracked", "mcp_call:allowed:error:untracked", "mcp_call:allowed:ok:untracked"}) {
		t.Fatalf("operations = %v, %v", got, err)
	}
	conv := seen.accepted(t).ConversationID
	if _, err := rt.Run(deadline(t), runtime.Request{Model: g.model(), Prompt: "continue", Conversation: conv}, nil); err != nil {
		t.Fatal(err)
	}
	if got := readMCPLog(t, log); strings.Count(got, "start pid=") != 1 || strings.Count(got, "call:record:once") != 1 {
		t.Fatalf("MCP log = %q", got)
	}
}

func TestRuntimeCancellationSettlesMCPWithUnknownEffect(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	def, log := mcpDefinition(t)
	g := newScripted(t, func(int, wire.Request) string { return calls(callBlock("hang", "mcp_call", `{"tool":"hang"}`)) })
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	done := make(chan inference.Result, 1)
	go func() {
		res, err := rt.Run(ctx, runtime.Request{Model: g.model(), Prompt: "hold", MCPServerFile: def}, nil)
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	awaitMCPCall(t, log, "hang")
	cancel()
	res := <-done
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if got := operations(rec); err != nil || !slices.Equal(got, []string{"mcp_call:allowed:cancelled:unknown"}) || len(g.requests()) != 1 {
		t.Fatalf("operations = %v, %v", got, err)
	}
}

const mcpOwnerEnv = "CALLOSUM_TEST_DURABLE_MCP_OWNER"

type mcpOwnerInput struct {
	DataDir, Workspace, Definition string
	Model                          inference.Config
}

func TestRuntimeMCPOwnerProcess(t *testing.T) {
	raw := os.Getenv(mcpOwnerEnv)
	if raw == "" {
		t.Skip("re-executed by the owner-death test")
	}
	var args mcpOwnerInput
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		t.Fatal(err)
	}
	res, err := runtime.New(runtime.Options{DataDir: args.DataDir, Workspace: args.Workspace}).Run(deadline(t), runtime.Request{Model: args.Model, Prompt: "hold", MCPServerFile: args.Definition}, nil)
	t.Fatalf("owner returned before being killed: %+v, %v", res, err)
}

func TestRuntimeMCPRecoveryNeverReplaysTheLostCall(t *testing.T) {
	rt, ws, dataDir := host(t, runtime.Seams{})
	def, log := mcpDefinition(t)
	g := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls(callBlock("lost", "mcp_call", `{"tool":"hang"}`))
		}
		if slices.Contains(toolNames(req), "mcp_call") {
			t.Error("continued run inherited the MCP server")
		}
		var text strings.Builder
		for _, message := range req.Messages {
			for _, block := range message.Blocks {
				text.WriteString(block.Text)
			}
		}
		if !strings.Contains(text.String(), "may have taken effect") {
			t.Error("continuation did not warn of the unknown effect")
		}
		return answer("done")
	})
	payload, err := json.Marshal(mcpOwnerInput{DataDir: dataDir, Workspace: ws, Model: g.model(), Definition: def})
	if err != nil {
		t.Fatal(err)
	}
	owner := exec.CommandContext(deadline(t), os.Args[0], "-test.run=^TestRuntimeMCPOwnerProcess$") //nolint:gosec // Re-executes only this test binary.
	owner.Env = append(os.Environ(), mcpOwnerEnv+"="+string(payload))
	var out strings.Builder
	owner.Stdout, owner.Stderr = &out, &out
	if startErr := owner.Start(); startErr != nil {
		t.Fatal(startErr)
	}
	t.Cleanup(func() {
		if owner.ProcessState == nil {
			_ = owner.Process.Kill()
			_ = owner.Wait()
		}
	})
	awaitMCPCall(t, log, "hang")
	if killErr := owner.Process.Kill(); killErr != nil {
		t.Fatal(killErr)
	}
	err = owner.Wait()
	if status, ok := owner.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGKILL {
		t.Fatalf("owner = %v: %s", err, out.String())
	}
	convs, err := rt.Conversations(t.Context())
	if err != nil || len(convs) != 1 {
		t.Fatalf("conversations = %+v, %v", convs, err)
	}
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Model: g.model(), Prompt: "continue", Conversation: convs[0].ID}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("continuation = %+v, %v", res, err)
	}
	unknown := seen.of(runtime.EventUnknownEffect)
	if len(unknown) != 1 || unknown[0].Operation.Tool != "mcp_call" {
		t.Fatalf("unknown operations = %+v", unknown)
	}
	rec, err := rt.RunRecord(t.Context(), unknown[0].RunID)
	if got := operations(rec); err != nil || !slices.Equal(got, []string{"mcp_call:allowed::unknown"}) {
		t.Fatalf("operations = %v, %v", got, err)
	}
	if got := readMCPLog(t, log); strings.Count(got, "start pid=") != 1 || strings.Count(got, "call:") != 1 {
		t.Fatalf("MCP log = %q", got)
	}
}

func TestScriptMCPDiscoveryAndCallAreScopedToOneTurn(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	def, _ := mcpDefinition(t)
	g := newScripted(t, func(n int, req wire.Request) string {
		switch n {
		case 0:
			return calls(callBlock("nested", "code", codeArgs(t, `print(describe_tool("record")["name"])
print(tools.mcp_call("record", {"note":"script"})["status"])`)))
		case 1:
			if got := resultOf(req, "nested"); got != "record\nok\n" {
				t.Errorf("MCP script: %q", got)
			}
		case 2:
			return calls(callBlock("catalog", "code", codeArgs(t, `print("mcp_call" in ALL_TOOLS, search_tools("record",namespace="mcp"))`)))
		case 3:
			if got := resultOf(req, "catalog"); got != "False []\n" {
				t.Errorf("unattached: %q", got)
			}
		}
		return answer("done")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Model: g.model(), Prompt: "use server", MCPServerFile: def}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.NestedCalls != 2 {
		t.Fatalf("attached turn: %+v %v", res, err)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if got := operations(rec); err != nil || !slices.Equal(got, []string{"code:allowed:ok:none", "mcp_list:allowed:ok:untracked", "mcp_call:allowed:ok:untracked"}) {
		t.Fatalf("operations: %v %v", got, err)
	}
	next, err := rt.Run(deadline(t), runtime.Request{Model: g.model(), Prompt: "without server", Conversation: seen.accepted(t).ConversationID}, nil)
	if err != nil || next.Outcome != inference.OutcomeCompleted || next.NestedCalls != 0 || len(g.requests()) != 4 {
		t.Fatalf("unattached turn: %+v %v", next, err)
	}
}
