package trace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestTraceparentRoundTrip(t *testing.T) {
	tc := Context{TraceID: NewTraceID(), SpanID: NewSpanID()}
	if !tc.Valid() {
		t.Fatalf("generated Context invalid: %+v", tc)
	}
	tp := tc.Traceparent()
	got, ok := ParseTraceparent(tp)
	if !ok {
		t.Fatalf("ParseTraceparent(%q) failed", tp)
	}
	if got != tc {
		t.Fatalf("got %+v, want %+v", got, tc)
	}
}

func TestParseTraceparentRejectsInvalid(t *testing.T) {
	cases := []string{
		"",
		"not-a-traceparent",
		"ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
		"00-short-00f067aa0ba902b7-01",
		"00-zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz-00f067aa0ba902b7-01",
	}
	for _, in := range cases {
		if _, ok := ParseTraceparent(in); ok {
			t.Errorf("ParseTraceparent(%q) succeeded, want false", in)
		}
	}
}

func TestRecorderDisabledPropagatesWithoutBuffering(t *testing.T) {
	r := NewRecorder(context.Background(), nil)
	ctx, root := r.Start(context.Background(), "axon.run", KindInternal, String(AttrAxonSessionID, "s1"))
	childCtx, child := r.Start(ctx, "execute_tool read", KindInternal)

	if root.TraceID != child.TraceID {
		t.Fatalf("trace IDs differ: %q vs %q", root.TraceID, child.TraceID)
	}
	if child.ParentSpanID != root.SpanID {
		t.Fatalf("parent span ID = %q, want %q", child.ParentSpanID, root.SpanID)
	}
	got, ok := FromContext(childCtx)
	if !ok || got.TraceID != child.TraceID || got.SpanID != child.SpanID {
		t.Fatalf("FromContext = (%+v, %v), want (%s, %s)", got, ok, child.TraceID, child.SpanID)
	}

	r.End(child, nil)
	r.End(root, nil)
	r.Flush()

	if len(r.spans) != 0 {
		t.Fatalf("disabled recorder buffered %d spans, want 0", len(r.spans))
	}
}

func TestRecorderInheritsParentTraceFromContext(t *testing.T) {
	parent := Context{TraceID: NewTraceID(), SpanID: NewSpanID()}
	ctx := WithContext(context.Background(), parent)

	r := NewRecorder(ctx, nil)
	_, child := r.Start(ctx, "axon.run", KindInternal)

	if child.TraceID != parent.TraceID {
		t.Fatalf("child TraceID = %q, want %q", child.TraceID, parent.TraceID)
	}
	if child.ParentSpanID != parent.SpanID {
		t.Fatalf("child ParentSpanID = %q, want %q", child.ParentSpanID, parent.SpanID)
	}
}

func TestOTLPExporterSendsValidJSONAndHeaders(t *testing.T) {
	var (
		mu      sync.Mutex
		gotAuth string
		gotCT   string
		gotPath string
		gotBody otlpPayload
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	exp := NewOTLPExporter(srv.URL+"/v1/traces", map[string]string{"Authorization": "Bearer secret"}, "axon", "0.1.0")
	r := NewRecorder(context.Background(), exp)
	ctx, root := r.Start(context.Background(), "axon.run", KindInternal, String(AttrAxonSessionID, "sess-1"))
	_, chat := r.Start(ctx, "chat gpt-5", KindClient,
		String(AttrGenAIOperation, "chat"),
		String(AttrGenAIRequestModel, "gpt-5"),
		Int(AttrGenAIInputTokens, 120),
		Float64(AttrAxonCostUSD, 0.0042),
		Bool(AttrAxonToolRead, true),
	)
	r.End(chat, errors.New("rate limited"))
	r.End(root, nil)
	r.Flush()

	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := exp.Wait(waitCtx); err != nil {
		t.Fatalf("Wait: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if gotPath != "/v1/traces" {
		t.Errorf("path = %q, want /v1/traces", gotPath)
	}
	if gotCT != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotCT)
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("Authorization = %q, want Bearer secret", gotAuth)
	}
	if len(gotBody.ResourceSpans) != 1 || len(gotBody.ResourceSpans[0].ScopeSpans) != 1 {
		t.Fatalf("unexpected OTLP structure: %+v", gotBody)
	}
	spans := gotBody.ResourceSpans[0].ScopeSpans[0].Spans
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want 2", len(spans))
	}
	if spans[0].Name != "chat gpt-5" || spans[0].Status.Code != int(StatusError) || spans[0].Status.Message != "rate limited" {
		t.Errorf("unexpected chat span: %+v", spans[0])
	}
	if spans[0].ParentSpanID != spans[1].SpanID {
		t.Errorf("chat ParentSpanID = %q, want root SpanID %q", spans[0].ParentSpanID, spans[1].SpanID)
	}
	if spans[1].Name != "axon.run" || spans[1].Status.Code != int(StatusOK) {
		t.Errorf("unexpected root span: %+v", spans[1])
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	if exp := FromEnv("dev"); exp != nil {
		t.Fatalf("expected nil exporter when env unset, got %+v", exp)
	}

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318/")
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "Authorization=Bearer%20tok, X-Team=core")
	t.Setenv("OTEL_SERVICE_NAME", "axon-dev")
	exp := FromEnv("1.2.3")
	if exp == nil {
		t.Fatal("expected non-nil exporter")
	}
	if exp.endpoint != "http://127.0.0.1:4318/v1/traces" {
		t.Errorf("endpoint = %q", exp.endpoint)
	}
	if exp.serviceName != "axon-dev" {
		t.Errorf("serviceName = %q", exp.serviceName)
	}
	if exp.headers["Authorization"] != "Bearer tok" || exp.headers["X-Team"] != "core" {
		t.Errorf("headers = %+v", exp.headers)
	}
}
