package rpc

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
)

func TestDriverStateRecoversSettlementAfterChildContinuation(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	t.Setenv("AXON_HOME", t.TempDir())
	root, cwd := t.TempDir(), t.TempDir()
	endpoint, token := testGateway(t)
	cfg, err := config.ExplicitSoma(t.Context(), root, endpoint, token, []string{"local/m"}, "local/m", "off")
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	cfg.Settings.Subagents = &enabled
	provider := &scriptedProvider{replies: []core.Message{
		{Role: core.RoleAssistant, StopReason: core.StopToolCalls, Blocks: []core.Block{{Type: core.BlockToolCall, CallID: "spawn", Name: "Agent", Args: json.RawMessage(`{"subagent_type":"general-purpose","description":"Blocked child fixture","prompt":"Return ok","run_in_background":true}`)}}},
		{Role: core.RoleAssistant, StopReason: core.StopEnd, Blocks: []core.Block{{Type: core.BlockText, Text: "Waiting for the child."}}},
		{Role: core.RoleAssistant, StopReason: core.StopEnd, Blocks: []core.Block{{Type: core.BlockText, Text: "Parent final: ok"}}},
	}}
	childStarted, releaseChild := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(releaseChild) })
	defer release()
	var blockChild sync.Once
	finalMissing := make(chan string, 1)

	// The broker loses the continuation's final notification, not the session.
	// Returning true preserves the live transport so a later attach can ask state.
	p := &driverTest{t: t, in: make(chan inputFrame, 1), out: make(chan map[string]interface{}, 128), done: make(chan error, 1)}
	go func() {
		p.done <- driveSession(t.Context(), p.in, func(frame interface{}) bool {
			if finished, ok := frame.(operationFinished); ok && finished.OperationID != "op1" {
				finalMissing <- finished.OperationID
				return true
			}
			data, err := json.Marshal(frame)
			if err != nil {
				t.Error(err)
				return false
			}
			var decoded map[string]interface{}
			if err := json.Unmarshal(data, &decoded); err != nil {
				t.Error(err)
				return false
			}
			p.out <- decoded
			return true
		}, app.Options{}, func(ctx context.Context, o app.Options) (*sessionRuntime, error) {
			o.Cwd, o.Config, o.Provider, o.Model, o.Thinking = cwd, cfg, provider, "local/m", "off"
			o.Isolated = true
			emit := o.SubagentEvent
			o.SubagentEvent = func(id string, event core.Event) {
				if event.Kind == core.EvRunStart {
					blockChild.Do(func() {
						close(childStarted)
						<-releaseChild
					})
				}
				emit(id, event)
			}
			return startSession(ctx, o)
		})
		close(p.out)
	}()

	p.hello()
	f := &frames{p: p}
	rootOp, _ := f.result(p.request("prompt", `{"text":"Delegate then summarize the child result","key":"job"}`))["operation_id"].(string)
	if rootOp == "" {
		t.Fatal("prompt did not return a root operation ID")
	}
	waitDriverSignal(t, childStarted)
	if finished := f.typ("operation_finished"); finished["operation_id"] != rootOp || finished["outcome"] != "completed" {
		t.Fatalf("root completion = %v", finished)
	}

	// This state request is a broker attach while the child outlives the root.
	pending := f.result(p.request("state", `{}`))
	if pending["running"] != false {
		t.Fatalf("waiting for child: state.running = %v, want false", pending["running"])
	}
	if settled, exists := pending["settled"]; !exists || settled != nil {
		t.Errorf("waiting for child: state.settled = %v (present %t), want explicit null", settled, exists)
	}

	release()
	continuation := f.typ("operation_started")
	// The initial operation_started may still be buffered by frames.result.
	if continuation["operation_id"] == rootOp {
		continuation = f.typ("operation_started")
	}
	finalOp, _ := continuation["operation_id"].(string)
	if continuation["kind"] != "continuation" || finalOp == "" || finalOp == rootOp {
		t.Fatalf("child completion did not start a parent continuation: %v", continuation)
	}
	assistant := f.find(func(frame map[string]interface{}) bool {
		return frame["type"] == "event" && frame["kind"] == "assistant" && frame["operation_id"] == finalOp
	})
	message := assistant["data"].(map[string]interface{})["message"].(map[string]interface{})
	blocks := message["blocks"].([]interface{})
	if len(blocks) != 1 || blocks[0].(map[string]interface{})["text"] != "Parent final: ok" {
		t.Fatalf("parent continuation assistant result = %v", message)
	}
	if missed := awaitDriver(t, finalMissing); missed != finalOp {
		t.Fatalf("missing final notification belonged to %q, want %q", missed, finalOp)
	}

	settledState := f.result(p.request("state", `{}`))
	if settledState["running"] != false {
		t.Fatalf("after continuation: state.running = %v, want false", settledState["running"])
	}
	settled, ok := settledState["settled"].(map[string]interface{})
	if !ok {
		t.Errorf("after missing final notification: state.settled = %v, want settlement object", settledState["settled"])
	} else {
		for key, want := range map[string]interface{}{"key": "job", "operation_id": rootOp, "outcome": "completed", "final_operation_id": finalOp} {
			if settled[key] != want {
				t.Errorf("state.settled.%s = %v, want %v", key, settled[key], want)
			}
		}
	}
	p.shutdown()
}
