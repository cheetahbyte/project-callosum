package inference

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
)

func TestCodeParallelEffectsAreBarriers(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", codeCall("batch", `
r = parallel([
    {"tool": "read", "args": {"path": "a"}},
    {"tool": "write", "args": {"path": "a", "content": "new"}},
    {"tool": "read", "args": {"path": "a"}},
])
print(r[0], r[2])
`)), reply("Done.", soma.StopEnd, nil)))
	cfg := f.config()
	cfg.ParallelWorkspaceReads = true
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	defer cancel()
	var state atomic.Bool
	res, err := runAgent(ctx, cfg, "read", nil, func(_ context.Context, name string, _ json.RawMessage) (string, error) {
		if name == "write" {
			state.Store(true)
			return `{"path":"a"}`, nil
		}
		if state.Load() {
			return "new", nil
		}
		return "old", nil
	})
	if err != nil || res.Outcome != OutcomeCompleted || res.NestedCalls != 3 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if got := sentResult(t, f, 1, "batch").Text(); got != "old new\n" {
		t.Fatalf("printed %q", got)
	}
}

func TestCodeParallelCancellationNeverDispatchesFollowingEffect(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", codeCall("batch", `
parallel([
    {"tool": "read", "args": {"path": "a"}},
    {"tool": "read", "args": {"path": "b"}},
    {"tool": "write", "args": {"path": "a", "content": "new"}},
])
`))))
	cfg := f.config()
	cfg.ParallelWorkspaceReads = true
	ctx, deadline := deadlineCtx(t, 5*time.Second)
	defer deadline()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var started, ended atomic.Int32
	var write atomic.Bool
	res, err := runAgent(ctx, cfg, "read", nil, func(ctx context.Context, name string, _ json.RawMessage) (string, error) {
		if name == "write" {
			write.Store(true)
			return `{"path":"a"}`, nil
		}
		if started.Add(1) == 2 {
			cancel()
		}
		<-ctx.Done()
		ended.Add(1)
		return "", ctx.Err()
	})
	if err != nil || res.Outcome != OutcomeCancelled || started.Load() != 2 || ended.Load() != 2 || write.Load() {
		t.Fatalf("result = %+v, %v; started %d, ended %d, wrote %t", res, err, started.Load(), ended.Load(), write.Load())
	}
}

func TestCodeParallelOverlapsReadsAndRecordsOrderedChildren(t *testing.T) {
	f := newFixture(t, scripted(toolReply("", codeCall("batch", `
r = parallel([{"tool": "read", "args": {"path": "a"}}, {"tool": "read", "args": {"path": "b"}}])
print(r[0], r[1])
`)), reply("Done.", soma.StopEnd, nil)))
	second := make(chan struct{})
	s := newFakeStore()
	cfg := f.config()
	cfg.ParallelWorkspaceReads = true
	ctx, cancel := deadlineCtx(t, 5*time.Second)
	defer cancel()
	res, err := RunDurable(ctx, cfg, "read", nil, Durable{RunID: "r", Recorder: s, Call: func(ctx context.Context, _ string, raw json.RawMessage) (string, error) {
		switch string(raw) {
		case `{"path":"a"}`:
			select {
			case <-second:
				return "first", nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		case `{"path":"b"}`:
			close(second)
			return "second", nil
		}
		return "", fmt.Errorf("unexpected args %s", raw)
	}})
	if err != nil || res.Outcome != OutcomeCompleted || res.NestedCalls != 2 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if got := sentResult(t, f, 1, "batch").Text(); got != "first second\n" {
		t.Fatalf("printed %q", got)
	}
	if len(s.intents) != 3 || len(s.opEnds) != 3 {
		t.Fatalf("intents = %+v, ends = %+v", s.intents, s.opEnds)
	}
	parent := s.intents[0].OperationID
	for i, in := range s.intents[1:] {
		if in.Parent != parent || in.Position != i || s.opEnds[i].OperationID != in.OperationID || s.opEnds[i].Result != "" {
			t.Fatalf("child %d: %+v; end %+v", i, in, s.opEnds[i])
		}
	}
}
