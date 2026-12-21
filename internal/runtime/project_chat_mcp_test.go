//go:build darwin || linux

package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
	"github.com/cheetahbyte/project-callosum/internal/mcp/mcptest"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func chatMCPDefinition(t *testing.T, name, mode string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	path, log := filepath.Join(dir, "server.json"), filepath.Join(dir, "server.log")
	data, err := json.Marshal(map[string]any{
		"name": name, "command": []string{os.Args[0]}, "cwd": dir,
		"env": map[string]string{mcptest.ModeEnv: mode, mcptest.LogEnv: log},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path, log
}

func chatIntegration(t *testing.T, rt *runtime.Runtime, action, value, assistantID string) runtime.IntegrationsView {
	t.Helper()
	view, err := rt.Integrations(t.Context(), action, value, assistantID)
	if err != nil {
		t.Fatalf("integration %s: %v", action, err)
	}
	return view
}

func TestProjectChatMCPRoutesAndRefreshesAssignmentsAfterReload(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	b := createAssistant(t, rt, "bee")
	addAgent(t, rt, p.ID, a.ID)
	addAgent(t, rt, p.ID, b.ID)
	alpha, alphaLog := chatMCPDefinition(t, "alpha", mcptest.ModeDefault)
	beta, betaLog := chatMCPDefinition(t, "beta", mcptest.ModeDefault)
	chatIntegration(t, rt, "add", alpha, "")
	chatIntegration(t, rt, "add", beta, "")
	rt = runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	if view := chatIntegration(t, rt, "test", "beta", ""); !slices.Contains(view.Tools, "record") {
		t.Fatalf("test discovery = %+v", view)
	}
	chatIntegration(t, rt, "assign", "alpha", a.ID)
	chatIntegration(t, rt, "assign", "beta", a.ID)
	// Use a fresh runtime after registration and assignment.
	rt = runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	betaBefore := readMCPLog(t, betaLog)
	g := newScripted(t, func(n int, req wire.Request) string {
		names := toolNames(req)
		if slices.Contains(names, mcp.ToolCall) != (n < 5) || slices.Contains(names, mcp.ToolList) != (n < 5) {
			t.Errorf("unexpected tools for request %d: %v", n, names)
			return answer("wrong tools")
		}
		switch n {
		case 0:
			return calls(callBlock("servers", mcp.ToolList, `{}`))
		case 1:
			if got := resultOf(req, "servers"); !strings.Contains(got, `"servers":["alpha","beta"]`) {
				t.Errorf("server directory = %q", got)
			}
			if readMCPLog(t, alphaLog) != "" || readMCPLog(t, betaLog) != betaBefore {
				t.Error("listing server names started a process")
			}
			return calls(callBlock("discover", mcp.ToolList, `{"server":"alpha"}`),
				callBlock("alpha", mcp.ToolCall, `{"server":"alpha","tool":"record","arguments":{"note":"first-alpha"}}`),
				callBlock("beta", mcp.ToolCall, `{"server":"beta","tool":"record","arguments":{"note":"first-beta"}}`))
		case 2:
			assertChatMCPReport(t, req, "discover", "alpha", mcp.StatusOK, "")
			if got := resultOf(req, "discover"); !strings.Contains(got, `"name":"record"`) {
				t.Errorf("selected server tools = %q", got)
			}
			assertChatMCPReport(t, req, "alpha", "alpha", mcp.StatusOK, "recorded")
			assertChatMCPReport(t, req, "beta", "beta", mcp.StatusOK, "recorded")
		case 3:
			return calls(callBlock("detached", mcp.ToolCall, `{"server":"alpha","tool":"record","arguments":{"note":"must-not-run"}}`),
				callBlock("later", mcp.ToolCall, `{"server":"beta","tool":"record","arguments":{"note":"later-beta"}}`))
		case 4:
			assertChatMCPReport(t, req, "detached", "", mcp.StatusRefused, "")
			assertChatMCPReport(t, req, "later", "beta", mcp.StatusOK, "recorded")
		}
		return answer("done")
	})
	ctx := deadline(t)
	first, result, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "call the two servers", runtime.AgentRunOptions{Model: g.model()})
	if err != nil || result.Outcome != inference.OutcomeCompleted || result.ToolCalls != 4 {
		t.Fatalf("first chat = %+v, %v", result, err)
	}
	chatIntegration(t, rt, "unassign", "alpha", a.ID)
	later, result, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "call again", runtime.AgentRunOptions{Model: g.model()})
	if err != nil || result.Outcome != inference.OutcomeCompleted || result.ToolCalls != 2 || later.ConversationID != first.ConversationID {
		t.Fatalf("later chat = %+v, %+v, %v", later, result, err)
	}
	if got := readMCPLog(t, alphaLog); strings.Count(got, "start pid=") != 1 || !strings.Contains(got, "call:record:first-alpha") || strings.Contains(got, "must-not-run") {
		t.Errorf("alpha log = %q", got)
	}
	if got := strings.TrimPrefix(readMCPLog(t, betaLog), betaBefore); strings.Count(got, "start pid=") != 2 || !strings.Contains(got, "call:record:first-beta") || !strings.Contains(got, "call:record:later-beta") {
		t.Errorf("beta chat log = %q", got)
	}
	for _, assistant := range []string{b.ID, a.ID} {
		if assistant == a.ID {
			chatIntegration(t, rt, "remove", "beta", "")
		}
		if _, res, err := rt.ProjectAgentChat(ctx, p.ID, assistant, "no integrations", runtime.AgentRunOptions{Model: g.model()}); err != nil || res.Outcome != inference.OutcomeCompleted {
			t.Fatalf("unattached chat = %+v, %v", res, err)
		}
	}
}

func assertChatMCPReport(t *testing.T, req wire.Request, id, server, status, content string) {
	t.Helper()
	var r mcp.Report
	if got := resultOf(req, id); json.Unmarshal([]byte(got), &r) != nil || r.Server != server || r.Status != status || r.Content != content {
		t.Errorf("%s result = %q", id, got)
	}
}

func TestProjectChatMCPRejectsChangedDefinitionBeforeDispatch(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	def, log := chatMCPDefinition(t, "changed", mcptest.ModeDefault)
	chatIntegration(t, rt, "add", def, "")
	chatIntegration(t, rt, "assign", "changed", a.ID)
	// Change the pin while leaving a valid, harmless definition.
	raw, err := os.ReadFile(def) //nolint:gosec // G304: chatMCPDefinition created this fixture under t.TempDir.
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(def, append(raw, '\n'), 0o600); writeErr != nil { //nolint:gosec // G703: mutate only the test-created fixture.
		t.Fatal(writeErr)
	}
	g := done(t)
	_, _, err = rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "call changed", runtime.AgentRunOptions{Model: g.model()})
	if err == nil || !strings.Contains(err.Error(), "definition changed") || len(g.requests()) != 0 || readMCPLog(t, log) != "" {
		t.Fatalf("changed definition: error = %v, model requests = %d, log = %q", err, len(g.requests()), readMCPLog(t, log))
	}
}

func TestProjectChatMCPIsolatesStartupFailureAndPreservesServerDenial(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	bad, badLog := chatMCPDefinition(t, "bad", mcptest.ModeBadVersion)
	good, goodLog := chatMCPDefinition(t, "good", mcptest.ModeDefault)
	chatIntegration(t, rt, "add", bad, "")
	chatIntegration(t, rt, "add", good, "")
	chatIntegration(t, rt, "assign", "bad", a.ID)
	chatIntegration(t, rt, "assign", "good", a.ID)
	g := newScripted(t, func(n int, req wire.Request) string {
		if n == 0 {
			return calls(callBlock("bad", mcp.ToolCall, `{"server":"bad","tool":"record"}`),
				callBlock("retry", mcp.ToolList, `{"server":"bad"}`),
				callBlock("deny", mcp.ToolCall, `{"server":"good","tool":"denied"}`),
				callBlock("good", mcp.ToolCall, `{"server":"good","tool":"echo","arguments":{"text":"still working"}}`))
		}
		assertChatMCPReport(t, req, "bad", "bad", mcp.StatusUnavailable, "")
		assertChatMCPReport(t, req, "retry", "bad", mcp.StatusUnavailable, "")
		assertChatMCPReport(t, req, "deny", "good", mcp.StatusToolError, mcptest.Denial)
		assertChatMCPReport(t, req, "good", "good", mcp.StatusOK, "still working")
		return answer("done")
	})
	_, result, err := rt.ProjectAgentChat(deadline(t), p.ID, a.ID, "try both", runtime.AgentRunOptions{Model: g.model()})
	if err != nil || result.Outcome != inference.OutcomeCompleted || len(g.requests()) != 2 {
		t.Fatalf("chat = %+v, %v", result, err)
	}
	if got := readMCPLog(t, badLog); strings.Count(got, "start pid=") != 1 || strings.Contains(got, "call:") {
		t.Errorf("bad server log = %q", got)
	}
	assertChatMCPStopped(t, goodLog)
}

func TestProjectChatMCPCancellationClosesAllStartedServers(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	idle, idleLog := chatMCPDefinition(t, "idle", mcptest.ModeDefault)
	held, heldLog := chatMCPDefinition(t, "held", mcptest.ModeDefault)
	chatIntegration(t, rt, "add", idle, "")
	chatIntegration(t, rt, "add", held, "")
	chatIntegration(t, rt, "assign", "idle", a.ID)
	chatIntegration(t, rt, "assign", "held", a.ID)
	g := newScripted(t, func(_ int, _ wire.Request) string {
		return calls(callBlock("idle", mcp.ToolList, `{"server":"idle"}`),
			callBlock("held", mcp.ToolCall, `{"server":"held","tool":"hang"}`),
			callBlock("after", mcp.ToolCall, `{"server":"idle","tool":"record"}`))
	})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	type reply struct {
		result inference.Result
		err    error
	}
	ended := make(chan reply, 1)
	go func() {
		_, result, err := rt.ProjectAgentChat(ctx, p.ID, a.ID, "wait for both", runtime.AgentRunOptions{Model: g.model()})
		ended <- reply{result, err}
	}()
	awaitMCPCall(t, heldLog, "hang")
	cancel()
	out := <-ended
	if out.err != nil || out.result.Outcome != inference.OutcomeCancelled || len(g.requests()) != 1 {
		t.Fatalf("cancelled chat = %+v, %v", out.result, out.err)
	}
	rec, err := rt.RunRecord(t.Context(), out.result.RunID)
	if ops := operations(rec); err != nil || !slices.Equal(ops, []string{"mcp_list:allowed:ok:untracked", "mcp_call:allowed:cancelled:unknown"}) {
		t.Fatalf("operations = %v, %v", ops, err)
	}
	assertChatMCPStopped(t, heldLog)
	assertChatMCPStopped(t, idleLog)
}

func assertChatMCPStopped(t *testing.T, logPath string) {
	t.Helper()
	var pid int
	log := readMCPLog(t, logPath)
	if _, err := fmt.Sscanf(log, "start pid=%d", &pid); err != nil || pid <= 0 {
		t.Fatalf("missing server PID in %q", log)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("server %d still present after turn: %v", pid, err)
	}
}

func TestStandaloneChatLoadsAssignedServerAndProfile(t *testing.T) {
	h := newSkillsHost(t)
	a := createAssistant(t, h.rt, "ada")
	h.put(h.home, "review", "USER_SKILL_MARKER")
	if err := h.rt.SetAssistantProfile(t.Context(), a.ID, runtime.AssistantProfile{Instructions: "PROFILE_MARKER", Skills: []string{"review"}}); err != nil {
		t.Fatal(err)
	}
	path, _ := chatMCPDefinition(t, "alpha", mcptest.ModeDefault)
	chatIntegration(t, h.rt, "add", path, "")
	chatIntegration(t, h.rt, "assign", "alpha", a.ID)
	gateway := newScripted(t, func(n int, req wire.Request) string {
		if !strings.Contains(req.System, "PROFILE_MARKER") || !strings.Contains(req.System, "USER_SKILL_MARKER") || !slices.Contains(toolNames(req), mcp.ToolCall) {
			t.Error("standalone chat missing profile, skill or MCP tool")
			return answer("missing")
		}
		if n == 0 {
			return calls(callBlock("record", mcp.ToolCall, `{"server":"alpha","tool":"record","arguments":{"note":"standalone"}}`))
		}
		assertChatMCPReport(t, req, "record", "alpha", mcp.StatusOK, "recorded")
		return answer("done")
	})
	result, err := h.rt.AssistantChat(deadline(t), a.ID, "hello", runtime.AgentRunOptions{Model: gateway.model()})
	if err != nil || result.FinalReply != "done" {
		t.Fatalf("reply %q, err %v", result.FinalReply, err)
	}
}
