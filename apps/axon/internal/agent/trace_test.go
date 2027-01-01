package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	"github.com/cheetahbyte/axon/internal/trace"
)

type memExporter struct {
	mu    sync.Mutex
	spans []trace.Span
}

func (e *memExporter) ExportAsync(spans []trace.Span) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.spans = append(e.spans, spans...)
}

func (e *memExporter) Wait(context.Context) error { return nil }

type scriptedProvider struct {
	mu           sync.Mutex
	step         int
	traceparents []string
	reqTraces    []string
}

func (p *scriptedProvider) Stream(ctx context.Context, req core.Request, _ func(core.Delta)) (core.Message, error) {
	p.mu.Lock()
	p.step++
	step := p.step
	p.traceparents = append(p.traceparents, trace.TraceparentFromContext(ctx))
	p.reqTraces = append(p.reqTraces, req.Traceparent)
	p.mu.Unlock()

	switch step {
	case 1:
		return core.Message{}, &core.ProviderError{Kind: core.ErrRateLimit, Message: "slow down"}
	case 2:
		return core.Message{
			Role: core.RoleAssistant,
			Blocks: []core.Block{{
				Type:   core.BlockToolCall,
				CallID: "c1",
				Name:   "outer",
				Args:   json.RawMessage(`{}`),
			}},
			Usage: &core.Usage{Input: 10, Output: 5},
		}, nil
	default:
		return core.Message{
			Role:   core.RoleAssistant,
			Blocks: []core.Block{{Type: core.BlockText, Text: "done"}},
			Usage:  &core.Usage{Input: 20, Output: 8},
		}, nil
	}
}

type funcTool struct {
	name string
	run  func(ctx context.Context, env core.ToolEnv, args json.RawMessage) core.ToolResult
}

func (t funcTool) Spec() core.ToolSpec {
	return core.ToolSpec{Name: t.name, Schema: json.RawMessage(`{"type":"object"}`)}
}

func (t funcTool) Run(ctx context.Context, env core.ToolEnv, args json.RawMessage) core.ToolResult {
	return t.run(ctx, env, args)
}

func spanAttr(s trace.Span, key string) any {
	for _, a := range s.Attrs {
		if a.Key == key {
			return a.Value
		}
	}
	return nil
}

func TestRunOutcome(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{nil, "ok"},
		{context.Canceled, "interrupted"},
		{fmt.Errorf("stream: %w", context.Canceled), "interrupted"},
		{context.DeadlineExceeded, "failed"},
		{errors.New("boom"), "failed"},
	}
	for _, tt := range tests {
		if got := runOutcome(tt.err); got != tt.want {
			t.Errorf("runOutcome(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestRunTracingAndSessionTelemetry(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	t.Setenv("AXON_RETRY_BASE_MS", "0")
	log := session.Create(t.TempDir(), "/tmp", "")
	exp := &memExporter{}
	prov := &scriptedProvider{}

	inner := funcTool{
		name: "inner",
		run: func(_ context.Context, _ core.ToolEnv, _ json.RawMessage) core.ToolResult {
			return core.TextResult("inner-ok")
		},
	}
	outer := funcTool{
		name: "outer",
		run: func(ctx context.Context, env core.ToolEnv, _ json.RawMessage) core.ToolResult {
			return env.Nested.Call(ctx, "inner", json.RawMessage(`{}`))
		},
	}

	a := New(Options{
		Provider:     prov,
		ProviderName: "demo",
		Model:        "m1",
		Tools:        []core.Tool{outer},
		Resolve: func(name string) (core.Tool, bool) {
			if name == "inner" {
				return inner, true
			}
			return nil, false
		},
		Log:      log,
		Exporter: exp,
	})

	if err := a.Run(context.Background(), userMessage("hello")); err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Verify provider received valid W3C traceparent on both ctx and req.Traceparent.
	if len(prov.traceparents) != 3 {
		t.Fatalf("provider calls = %d, want 3", len(prov.traceparents))
	}
	for i, tp := range prov.traceparents {
		if _, ok := trace.ParseTraceparent(tp); !ok {
			t.Errorf("call %d invalid ctx traceparent %q", i, tp)
		}
		if prov.reqTraces[i] != tp {
			t.Errorf("call %d req.Traceparent = %q, want %q", i, prov.reqTraces[i], tp)
		}
	}

	// Verify exported span tree: 2 chat + 1 outer + 1 inner + 1 axon.run = 5 spans.
	exp.mu.Lock()
	spans := append([]trace.Span(nil), exp.spans...)
	exp.mu.Unlock()
	if len(spans) != 5 {
		t.Fatalf("exported %d spans, want 5: %+v", len(spans), spans)
	}
	traceID := spans[0].TraceID
	byName := map[string]trace.Span{}
	for _, s := range spans {
		if s.TraceID != traceID {
			t.Errorf("span %q TraceID = %q, want %q", s.Name, s.TraceID, traceID)
		}
		byName[s.Name] = s
	}
	root := byName["axon.run"]
	outerSpan := byName["execute_tool outer"]
	innerSpan := byName["execute_tool inner"]
	if outerSpan.ParentSpanID != root.SpanID {
		t.Errorf("outer ParentSpanID = %q, want root %q", outerSpan.ParentSpanID, root.SpanID)
	}
	if innerSpan.ParentSpanID != outerSpan.SpanID {
		t.Errorf("inner ParentSpanID = %q, want outer %q", innerSpan.ParentSpanID, outerSpan.SpanID)
	}
	if got := spanAttr(root, trace.AttrAxonRunOutcome); got != "ok" {
		t.Errorf("run outcome = %v, want ok", got)
	}
	if got := spanAttr(innerSpan, trace.AttrAxonResultBytes); got != int64(len("inner-ok")) {
		t.Errorf("inner result bytes = %v, want %d", got, len("inner-ok"))
	}

	// Verify session log has retry + tool_nested + trace IDs, and replays cleanly.
	h, err := session.OpenHistory(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	entries, _, err := h.Before(h.End(), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var sawRetry, sawNested, sawTracedMsg bool
	for _, e := range entries {
		switch e.Kind {
		case session.KindRetry:
			sawRetry = true
			if e.TraceID != traceID {
				t.Errorf("retry TraceID = %q, want %q", e.TraceID, traceID)
			}
		case session.KindToolNested:
			sawNested = true
			if e.Text != "inner" || e.TraceID != traceID || e.ParentSpanID != outerSpan.SpanID {
				t.Errorf("unexpected nested entry: %+v", e)
			}
		case session.KindMessage:
			if e.TraceID == traceID && e.SpanID != "" {
				sawTracedMsg = true
			}
		}
	}
	if !sawRetry || !sawNested || !sawTracedMsg {
		t.Fatalf("missing telemetry entries: retry=%v nested=%v tracedMsg=%v", sawRetry, sawNested, sawTracedMsg)
	}

	replayed, err := session.Open(log.Path())
	if err != nil {
		t.Fatal(err)
	}
	// user + assistant(call) + toolResult + assistant(final) = 4 messages.
	if got := len(replayed.Messages()); got != 4 {
		t.Fatalf("replayed Messages = %d, want 4", got)
	}
}

func TestSpanInput(t *testing.T) {
	long := strings.Repeat("a", spanInputMax-1) + "é" + "tail"
	for _, tc := range []struct {
		tool, args, want string
	}{
		{"bash", `{"command":"go test ./...","path":"x"}`, "go test ./..."},
		{"read", `{"path":"a/b.go","command":"x"}`, "a/b.go"},
		{"write", `{"path":"w.txt","content":"c"}`, "w.txt"},
		{"edit", `{"path":"e.txt"}`, "e.txt"},
		{"ls", `{"path":"dir"}`, "dir"},
		{"ls", `{}`, ""},
		{"read", `{"path":""}`, ""},
		{"read", `not json`, ""},
		{"read", ``, ""},
		{"grep", `{"path":"dir","query":"q"}`, ""},
		// The two-byte rune straddles the limit, so the cut falls before it.
		{"bash", `{"command":"` + long + `"}`, strings.Repeat("a", spanInputMax-1) + "…"},
	} {
		if got := spanInput(tc.tool, json.RawMessage(tc.args)); got != tc.want {
			t.Errorf("spanInput(%s, %.40s) = %q, want %q", tc.tool, tc.args, got, tc.want)
		}
	}
}

func TestSpanErrorText(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  core.ToolResult
		want string
	}{
		{"first non-empty line", core.ErrorResult("\n  \n no such file: x \nhint"), "no such file: x"},
		{"detail wins over text", core.ToolResult{IsError: true, Detail: "Script error (script): boom", Blocks: []core.Block{{Type: core.BlockText, Text: "Script failed\nOutput:"}}}, "Script error (script): boom"},
		{"blank detail falls back to text", core.ToolResult{IsError: true, Detail: " \n", Blocks: []core.Block{{Type: core.BlockText, Text: "oops"}}}, "oops"},
		{"detail cut on a rune boundary", core.ToolResult{IsError: true, Detail: strings.Repeat("a", spanErrorMax-1) + "é"}, strings.Repeat("a", spanErrorMax-1)},
		{"no blocks", core.ToolResult{IsError: true}, "tool call failed"},
		{"blank text", core.ErrorResult(" \n"), "tool call failed"},
		{"cut on a rune boundary", core.ErrorResult(strings.Repeat("a", spanErrorMax-1) + "é"), strings.Repeat("a", spanErrorMax-1)},
	} {
		if got := spanErrorText(tc.res); got != tc.want {
			t.Errorf("%s: spanErrorText = %q, want %q", tc.name, got, tc.want)
		}
	}
}
