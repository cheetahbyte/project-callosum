package trace

import (
	"context"
	"sync"
	"time"
)

// SpanKind matches OTLP Span.SpanKind values.
type SpanKind int

// These span kinds distinguish internal work from outbound requests.
const (
	KindInternal SpanKind = 1
	KindClient   SpanKind = 3
)

// StatusCode matches OTLP Status.StatusCode values.
type StatusCode int

// These status codes represent unset, successful, and failed spans.
const (
	StatusUnset StatusCode = 0
	StatusOK    StatusCode = 1
	StatusError StatusCode = 2
)

// OpenTelemetry GenAI Semantic Convention and axon attribute keys.
const (
	AttrGenAIOperation           = "gen_ai.operation.name"
	AttrGenAIProvider            = "gen_ai.provider.name"
	AttrGenAIRequestModel        = "gen_ai.request.model"
	AttrGenAIInputTokens         = "gen_ai.usage.input_tokens"                // #nosec G101 -- OTel attribute name, not a credential
	AttrGenAIOutputTokens        = "gen_ai.usage.output_tokens"               // #nosec G101 -- OTel attribute name, not a credential
	AttrGenAICacheReadTokens     = "gen_ai.usage.cache_read.input_tokens"     // #nosec G101 -- OTel attribute name, not a credential
	AttrGenAICacheCreationTokens = "gen_ai.usage.cache_creation.input_tokens" // #nosec G101 -- OTel attribute name, not a credential
	AttrGenAIFinishReason        = "gen_ai.response.finish_reasons"
	AttrGenAIToolName            = "gen_ai.tool.name"
	AttrGenAIToolCallID          = "gen_ai.tool.call.id"

	AttrAxonSessionID    = "axon.session.id"
	AttrAxonCwd          = "axon.cwd" // working directory of the run
	AttrAxonSubagentID   = "axon.subagent.id"
	AttrAxonSubagentName = "axon.subagent.name"
	AttrAxonToolNested   = "axon.tool.nested"
	AttrAxonToolRead     = "axon.tool.read"
	AttrAxonThinking     = "axon.request.thinking"
	AttrAxonRetryAttempt = "axon.retry.attempt"
	AttrAxonRetryDelayMS = "axon.retry.delay_ms"
	AttrAxonCostUSD      = "axon.usage.cost_usd"
	AttrAxonRunOutcome   = "axon.run.outcome"       // ok, interrupted, or failed
	AttrAxonResultBytes  = "axon.tool.result_bytes" // text bytes the model receives
	AttrAxonToolInput    = "axon.tool.input"        // bash command or file path, truncated
)

// Attr is a typed key-value span attribute.
type Attr struct {
	Key   string
	Value any
}

// String returns a string-valued attribute with the given key.
func String(k, v string) Attr { return Attr{Key: k, Value: v} }

// Int returns an attribute that stores v as an int64.
func Int(k string, v int) Attr { return Attr{Key: k, Value: int64(v)} }

// Int64 returns an int64-valued attribute with the given key.
func Int64(k string, v int64) Attr { return Attr{Key: k, Value: v} }

// Float64 returns a float64-valued attribute with the given key.
func Float64(k string, v float64) Attr { return Attr{Key: k, Value: v} }

// Bool returns a boolean-valued attribute with the given key.
func Bool(k string, v bool) Attr { return Attr{Key: k, Value: v} }

// Span is a single recorded operation within a trace.
type Span struct {
	TraceID       string
	SpanID        string
	ParentSpanID  string
	Name          string
	Kind          SpanKind
	StartTime     time.Time
	EndTime       time.Time
	StatusCode    StatusCode
	StatusMessage string
	Attrs         []Attr
}

// Context returns the W3C trace Context for s.
func (s *Span) Context() Context {
	if s == nil {
		return Context{}
	}
	return Context{TraceID: s.TraceID, SpanID: s.SpanID}
}

// Exporter delivers completed spans of a run.
type Exporter interface {
	ExportAsync(spans []Span)
	Wait(ctx context.Context) error
}

// Recorder collects spans for one run and propagates W3C trace Context.
// When exporter is nil, Recorder still generates and propagates trace/span IDs
// for session log correlation and traceparent headers, without buffering spans.
type Recorder struct {
	exporter Exporter
	collect  bool

	mu      sync.Mutex
	traceID string
	spans   []Span
}

// NewRecorder creates a per-run Recorder. If ctx already carries a valid
// trace Context (for example, a subagent spawned by a parent tool call),
// its TraceID is inherited.
func NewRecorder(ctx context.Context, exporter Exporter) *Recorder {
	tid := ""
	if tc, ok := FromContext(ctx); ok {
		tid = tc.TraceID
	} else {
		tid = NewTraceID()
	}
	return &Recorder{
		exporter: exporter,
		collect:  exporter != nil,
		traceID:  tid,
	}
}

// TraceID returns the run's trace ID.
func (r *Recorder) TraceID() string {
	if r == nil {
		return ""
	}
	return r.traceID
}

// Start begins a span parented under ctx's current span (if any) and returns
// a child context carrying the new span's Context.
func (r *Recorder) Start(ctx context.Context, name string, kind SpanKind, attrs ...Attr) (context.Context, *Span) {
	tid := r.traceID
	parentID := ""
	if tc, ok := FromContext(ctx); ok {
		tid = tc.TraceID
		parentID = tc.SpanID
	}
	sid := NewSpanID()
	s := &Span{
		TraceID:      tid,
		SpanID:       sid,
		ParentSpanID: parentID,
		Name:         name,
		Kind:         kind,
		StartTime:    time.Now(),
	}
	if r.collect && len(attrs) > 0 {
		s.Attrs = append([]Attr(nil), attrs...)
	}
	return WithContext(ctx, Context{TraceID: tid, SpanID: sid}), s
}

// End finishes s and buffers it for export when an exporter is configured.
func (r *Recorder) End(s *Span, err error, attrs ...Attr) {
	if r == nil || s == nil || !r.collect {
		return
	}
	s.EndTime = time.Now()
	if err != nil {
		s.StatusCode = StatusError
		s.StatusMessage = err.Error()
	} else if s.StatusCode == StatusUnset {
		s.StatusCode = StatusOK
	}
	if len(attrs) > 0 {
		s.Attrs = append(s.Attrs, attrs...)
	}
	r.mu.Lock()
	r.spans = append(r.spans, *s)
	r.mu.Unlock()
}

// Flush hands all buffered spans to the exporter and clears the buffer.
// Called once at run end so idle instances run no timers or background loops.
func (r *Recorder) Flush() {
	if r == nil || !r.collect || r.exporter == nil {
		return
	}
	r.mu.Lock()
	spans := r.spans
	r.spans = nil
	r.mu.Unlock()
	if len(spans) == 0 {
		return
	}
	r.exporter.ExportAsync(spans)
}
