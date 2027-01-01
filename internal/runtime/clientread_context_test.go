package runtime_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestReadConversationReportsContextUsage(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("a saved answer") })
	var first events
	if _, err := rt.Run(deadline(t), runtime.Request{Prompt: "hello", Model: gateway.model()}, first.observe); err != nil {
		t.Fatal(err)
	}
	id := first.accepted(t).ConversationID
	usage := func() runtime.ContextUsage {
		t.Helper()
		view, err := rt.ReadConversation(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if view.Context == nil {
			t.Fatal("no context usage")
		}
		want, err := rt.Context(t.Context(), id, 0)
		if err != nil {
			t.Fatal(err)
		}
		if view.Context.Bytes != want.Bytes || view.Context.Limit != want.Limit {
			t.Errorf("usage = %+v, want %d of %d", *view.Context, want.Bytes, want.Limit)
		}
		return *view.Context
	}
	before := usage()
	if before.Bytes <= 0 || before.Bytes >= before.Limit {
		t.Fatalf("usage = %+v, want part of the limit", before)
	}
	var second events
	if _, err := rt.Run(deadline(t), runtime.Request{Conversation: id, Prompt: "and again", Model: gateway.model()}, second.observe); err != nil {
		t.Fatal(err)
	}
	if after := usage(); after.Bytes <= before.Bytes {
		t.Errorf("usage after a second turn = %d bytes, want more than %d", after.Bytes, before.Bytes)
	}
}

func TestContextReadsReportTheEnforcedLimitAndTokenWindow(t *testing.T) {
	for name, c := range map[string]struct {
		model, effort, metadata string
		limit, window           int
	}{
		"advertised": {"test-model", "high", `,"contextWindow":200000`, 150000, 200000},
		"bounded":    {"test-model", "high", `,"contextWindow":10000000`, 4194304, 10000000},
		"known":      {"claude-opus-5.6", "", "", 750000, 0},
		"unknown":    {"test-model", "high", "", 262144, 0},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			gateway, _ := contextGateway(t, c.metadata)
			model := gateway.model()
			model.Model, model.Effort = c.model, c.effort
			_, accepted := lifeComplete(t, rt, runtime.Request{Model: model, Prompt: "hello"})
			id := accepted.ConversationID
			requireContextLimit(t, rt, id, c.limit, c.window)
			half := strings.Repeat("a", c.limit/2)
			lifeComplete(t, rt, runtime.Request{Model: model, Conversation: id, Prompt: half})
			requireContextRefusal(t, rt, runtime.Request{Model: model, Conversation: id, Prompt: half}, c.limit)
		})
	}
}

func TestContextReadForgetsTheWindowOfAnEarlierModel(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway, _ := contextGateway(t, `,"contextWindow":200000`)
	model := gateway.model()
	model.Effort = "high"
	_, accepted := lifeComplete(t, rt, runtime.Request{Model: model, Prompt: "hello"})
	requireContextLimit(t, rt, accepted.ConversationID, 150000, 200000)
	model.Model, model.Effort = "other-model", "default"
	lifeComplete(t, rt, runtime.Request{Model: model, Conversation: accepted.ConversationID, Prompt: "again"})
	requireContextLimit(t, rt, accepted.ConversationID, 262144, 0)
}

func TestContextReadOfAChildReportsItsInheritedWindow(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScriptedWithCatalog(t, func(_ int, req wire.Request) string {
		if delegFrom(req, "child-brief") || len(req.Messages) > 1 {
			return answer("done")
		}
		return calls(callBlock("p1", "delegate", `{"brief":"child-brief"}`))
	}, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(wire.HeaderProtocol, "2")
		_, _ = fmt.Fprint(w, `{"models":[{"id":"test-model","thinking":["high"],"contextWindow":200000}]}`)
	})
	model := gateway.model()
	model.Effort = "high"
	_, accepted := lifeComplete(t, rt, runtime.Request{Model: model, Prompt: "delegate"})
	children, err := rt.ReadConversationSubagents(t.Context(), accepted.ConversationID)
	if err != nil || len(children) != 1 {
		t.Fatalf("children = %+v, %v", children, err)
	}
	child, err := rt.ReadRun(t.Context(), children[0].RunID)
	if err != nil {
		t.Fatal(err)
	}
	requireContextLimit(t, rt, child.Run.ConversationID, 150000, 200000)
}

func TestContextReadDoesNotPresentEarlierUsageAsTheLastRequest(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		switch n {
		case 0:
			return strings.TrimSuffix(answer("first"), "}") + activityUsage
		case 1:
			return "error:no answer"
		default:
			return answer("no usage")
		}
	})
	_, accepted := lifeComplete(t, rt, runtime.Request{Model: gateway.model(), Prompt: "one"})
	id := accepted.ConversationID
	last := func() *runtime.ContextRequestView {
		t.Helper()
		view, err := rt.ReadContext(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return view.LastRequest
	}
	want := runtime.ContextRequestView{Input: 12, CacheRead: 4, CacheWrite: 1}
	if got := last(); got == nil || *got != want {
		t.Fatalf("last request = %+v, want %+v", got, want)
	}
	res, err := rt.Run(deadline(t), runtime.Request{Model: gateway.model(), Conversation: id, Prompt: "two"}, nil)
	if err != nil || res.Outcome != inference.OutcomeFailed {
		t.Fatalf("second run = %+v, %v", res, err)
	}
	if got := last(); got == nil || *got != want {
		t.Fatalf("after an unanswered request = %+v, want %+v", got, want)
	}
	lifeComplete(t, rt, runtime.Request{Model: gateway.model(), Conversation: id, Prompt: "three"})
	if got := last(); got != nil {
		t.Fatalf("after an answer without usage = %+v, want none", *got)
	}
}

func requireContextLimit(t *testing.T, rt *runtime.Runtime, id string, limit, window int) {
	t.Helper()
	usage, err := rt.ReadContext(t.Context(), id)
	if err != nil || usage.Limit != limit || usage.WindowTokens != window {
		t.Fatalf("context = %+v, %v; want %d bytes, %d tokens", usage, err, limit, window)
	}
	conversation, err := rt.ReadConversation(t.Context(), id)
	if err != nil || conversation.Context == nil || conversation.Context.Limit != limit {
		t.Fatalf("conversation context = %+v, %v; want limit %d", conversation.Context, err, limit)
	}
	view, err := rt.Context(t.Context(), id, 0)
	if err != nil || view.Limit != limit {
		t.Fatalf("headroom limit = %d, %v; want %d", view.Limit, err, limit)
	}
}
