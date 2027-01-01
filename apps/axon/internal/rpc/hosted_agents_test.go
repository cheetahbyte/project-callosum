package rpc

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/subagent"
)

func TestHostedAgentsSnapshotOmitsFinishedWorkersFromRowsAndLeadTokens(t *testing.T) {
	now := time.Now()
	snapshot := activeAgentSnapshot([]subagent.Info{
		{ID: "lead", Nick: "Cedar", Name: "General", CanDelegate: true, Model: "local/m", State: subagent.StateWorking, Started: now.Add(-time.Second), Usage: core.Usage{Input: 200, Output: 20}},
		{ID: "done", ParentID: "lead", State: subagent.StateCompleted, Usage: core.Usage{Input: 100, Output: 10}},
		{ID: "wait", ParentID: "lead", State: subagent.StateNeedsInput, Activity: "Which path?", Started: now, Usage: core.Usage{Input: 30, Output: 5}},
	}, now)
	if len(snapshot) != 2 || snapshot[0].ID != "lead" || snapshot[1].ID != "wait" {
		t.Fatalf("snapshot = %+v, want only lead and waiting child", snapshot)
	}
	if got := snapshot[0]; got.Tokens != 75 || got.Name != "Cedar" || got.Model != "local/m" || got.AgeMS != 1000 {
		t.Fatalf("lead = %+v, want Cedar, local/m, 75 own tokens and age 1s", got)
	}
	if got := snapshot[1]; got.ParentID != "lead" || got.State != subagent.StateNeedsInput || got.Activity != "Which path?" {
		t.Fatalf("worker = %+v, want a waiting worker under lead", got)
	}
}

func TestHostedAgentsDispatchReturnsEmptyListWithoutSubagents(t *testing.T) {
	rt := newDriverRuntime(t)
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return rt, nil }, nil)
	p.hello()
	f := &frames{p: p}
	result := f.result(p.request("agents", `{}`))
	if agents, ok := result["agents"].([]any); !ok || len(agents) != 0 {
		t.Fatalf("agents reply = %v, want empty array", result)
	}
	p.shutdown()
}

type hostedAgentsProvider struct{}

func (hostedAgentsProvider) Stream(ctx context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	last := req.Messages[len(req.Messages)-1]
	switch {
	case last.Role == core.RoleUser && strings.Contains(last.Text(), "block this worker"):
		<-ctx.Done()
		return core.Message{}, ctx.Err()
	case last.Role == core.RoleUser && last.Text() == "delegate work":
		return core.Message{Role: core.RoleAssistant, StopReason: core.StopToolCalls, Blocks: []core.Block{
			{Type: core.BlockToolCall, Name: "Agent", CallID: "spawn", Args: json.RawMessage(`{"subagent_type":"general-purpose","description":"Worker fixture","prompt":"block this worker","run_in_background":true}`)},
		}}, nil
	default:
		return core.Message{Role: core.RoleAssistant, StopReason: core.StopEnd, Blocks: []core.Block{{Type: core.BlockText, Text: "Done"}}}, nil
	}
}

func TestHostedAgentsStopsTheListedWorker(t *testing.T) {
	root, cwd := t.TempDir(), t.TempDir()
	t.Setenv("AXON_HOME", root)
	endpoint, token := testGateway(t)
	cfg, err := config.ExplicitSoma(t.Context(), root, endpoint, token, []string{"local/m"}, "local/m", "off")
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	cfg.Settings.Subagents = &enabled
	p := runDriverTest(t, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
		o.Cwd, o.Config, o.Model, o.Thinking, o.Provider = cwd, cfg, "local/m", "off", hostedAgentsProvider{}
		o.Isolated = true
		return startSession(ctx, o)
	}, nil)
	p.hello()
	f := &frames{p: p}
	rootOp := f.result(p.request("prompt", `{"text":"delegate work"}`))["operation_id"]
	f.find(func(frame map[string]any) bool {
		return frame["type"] == "operation_finished" && frame["operation_id"] == rootOp
	})
	active, ok := f.result(p.request("agents", `{}`))["agents"].([]any)
	if !ok || len(active) != 1 {
		t.Fatalf("expected the blocked worker to be listed, got %v", active)
	}
	worker := active[0].(map[string]any)
	if worker["task"] != "Worker fixture" || worker["state"] != string(subagent.StateWorking) {
		t.Fatalf("unexpected worker: %v", worker)
	}
	stopParams, err := json.Marshal(map[string]any{"id": worker["id"]})
	if err != nil {
		t.Fatal(err)
	}
	f.result(p.request("stop_agent", string(stopParams)))
	continuation := f.find(func(frame map[string]any) bool {
		return frame["type"] == "operation_started" && frame["kind"] == "continuation"
	})
	f.find(func(frame map[string]any) bool {
		return frame["type"] == "operation_finished" && frame["operation_id"] == continuation["operation_id"]
	})
	result := f.result(p.request("agents", `{}`))
	if active, ok := result["agents"].([]any); !ok || len(active) != 0 {
		t.Fatalf("stopped worker still listed: %v", result)
	}
	p.shutdown()
}

func TestHostedAgentsStopRejectsBlankID(t *testing.T) {
	_, err := (&driver{}).stopAgent(json.RawMessage(`{"id":" "}`))
	if err == nil || err.Code != "invalid_params" {
		t.Fatalf("stop_agent for blank ID = %v, want invalid_params", err)
	}
}
