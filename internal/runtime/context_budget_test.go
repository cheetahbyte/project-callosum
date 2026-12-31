package runtime_test

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestAdvertisedContextAdmitsUnlistedModel(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway, lookups := contextGateway(t, `,"contextWindow":1000000`)
	model := gateway.model()
	model.Effort = "high"
	prompt := strings.Repeat("a", 264379)
	lifeComplete(t, rt, runtime.Request{Model: model, Prompt: prompt})
	if reqs := gateway.requests(); len(reqs) != 1 || lastText(reqs[0]) != prompt {
		t.Fatalf("expected one request with the entire prompt; got %d requests", len(reqs))
	}
	if got := lookups.Load(); got != 1 {
		t.Fatalf("catalog requests = %d, want 1", got)
	}
}

func TestMissingAdvertisedContextKeepsBoundedFallback(t *testing.T) {
	for _, effort := range []string{"high", ""} {
		t.Run("effort="+effort, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			gateway, lookups := contextGateway(t, "")
			model := gateway.model()
			model.Effort = effort
			requireContextRefusal(t, rt, runtime.Request{Model: model, Prompt: strings.Repeat("a", 264379)}, 262144)
			var want int32
			if effort != "" {
				want = 1
			}
			if lookups.Load() != want || len(gateway.requests()) != 0 {
				t.Fatalf("catalog=%d, inference=%d; want %d and 0", lookups.Load(), len(gateway.requests()), want)
			}
		})
	}
}

func TestAdvertisedContextCannotExceedUpperBound(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway, _ := contextGateway(t, `,"contextWindow":10000000`)
	model := gateway.model()
	model.Effort = "high"
	_, first := lifeComplete(t, rt, runtime.Request{Model: model, Prompt: strings.Repeat("a", 3<<20)})
	requireContextRefusal(t, rt, runtime.Request{Model: model, Conversation: first.ConversationID, Prompt: strings.Repeat("b", 2<<20)}, 4194304)
	if got := len(gateway.requests()); got != 1 {
		t.Fatalf("inference requests = %d, want 1", got)
	}
}

func requireContextRefusal(t *testing.T, rt *runtime.Runtime, req runtime.Request, limit int) {
	t.Helper()
	var seen events
	_, err := rt.Run(deadline(t), req, seen.observe)
	var refusal *runtime.RefusalError
	if !errors.As(err, &refusal) || refusal.Reason != runtime.RefusedContext || refusal.Limit == nil || refusal.Limit.Limit != limit {
		t.Fatalf("expected context refusal at %d bytes; got %v", limit, err)
	}
	if len(seen.of(runtime.EventAccepted)) != 0 {
		t.Fatal("refused turn was accepted")
	}
}

func contextGateway(t *testing.T, metadata string) (*scripted, *atomic.Int32) {
	t.Helper()
	var lookups atomic.Int32
	gateway := newScriptedWithCatalog(t, func(_ int, _ wire.Request) string { return answer("ok") }, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/info" || r.URL.Query().Get("upstream") != "fixture" {
			t.Errorf("unexpected catalog request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		lookups.Add(1)
		w.Header().Set(wire.HeaderProtocol, "2")
		_, _ = fmt.Fprintf(w, `{"models":[{"id":"test-model","thinking":["high"]%s}]}`, metadata)
	})
	return gateway, &lookups
}
