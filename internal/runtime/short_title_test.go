package runtime_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func titleGateway(t *testing.T, model, reply string) *scripted {
	t.Helper()
	return newCatalogGateway(t, func(_ int, req wire.Request) string {
		if req.Model == "test-model" {
			return answer("Chat reply")
		}
		return reply
	}, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/upstreams":
			_, _ = fmt.Fprint(w, `{"upstreams":["economy"]}`)
		case "/v1/info":
			_, _ = fmt.Fprintf(w, `{"models":[{"id":%q,"thinking":["off"]}]}`, model)
		default:
			t.Errorf("unexpected lookup %s", r.URL)
		}
	})
}

func TestGeneratedTitleSurvivesReloadWithoutChangingTheChat(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	const model = "deepseek-v4.1-flash"
	const title = "Grüße aus München"
	gateway := titleGateway(t, model, answer(title))
	var tasks []func(context.Context)
	req := runtime.Request{Model: gateway.model(), Prompt: strings.Repeat("ü", 1000) + "OMITTED", RequestID: "original",
		ScheduleTitle: func(task func(context.Context)) { tasks = append(tasks, task) }}
	res, first := lifeComplete(t, rt, req)
	if len(tasks) != 1 || res.Text != "Chat reply" {
		t.Fatalf("tasks %d, reply %q", len(tasks), res.Text)
	}
	before, err := rt.ReadThreads(t.Context())
	if err != nil || len(before.Threads) != 1 {
		t.Fatal(before, err)
	}
	tasks[0](t.Context())
	calls := gateway.requests()
	if len(calls) != 2 || calls[1].Model != model || gateway.requestedUpstreams()[1] != "economy" || calls[1].Thinking != "off" ||
		len(calls[1].Tools) != 0 || len(calls[1].Messages) != 1 || calls[1].Messages[0].Text() != strings.Repeat("ü", 1000) {
		t.Fatalf("unexpected title request: %+v", calls)
	}
	fresh := reopen(data, dir)
	after, err := fresh.ReadProjectThreads(t.Context())
	if err != nil || len(after.Threads) != 1 {
		t.Fatal(after, err)
	}
	got := after.Threads[0]
	if got.Title != title || got.OriginalTitle != before.Threads[0].Title || got.Updated != before.Threads[0].Updated {
		t.Fatalf("saved thread %+v", got)
	}
	_, err = fresh.Run(t.Context(), req, nil)
	if dup := lifeRefusal(t, err, runtime.RefusedDuplicate); dup.RunID != first.RunID {
		t.Fatal("duplicate lost the original run")
	}
	req.RequestID, req.Conversation, req.Prompt = "follow-up", first.ConversationID, "Continue"
	lifeComplete(t, fresh, req)
	view, err := fresh.ReadConversation(t.Context(), first.ConversationID)
	if err != nil || len(view.Turns) != 2 || view.Turns[0].Answer != "Chat reply" {
		t.Fatal(view, err)
	}
	req.RequestID, req.Conversation, req.Name = "named", "", "My own name"
	lifeComplete(t, fresh, req)
	if len(tasks) != 1 || len(gateway.requests()) != 4 {
		t.Fatal("duplicate, follow-up, named chat or read scheduled another title")
	}
}

func TestUnavailableChatTitleKeepsOriginal(t *testing.T) {
	for _, tc := range []struct{ name, model, response string }{
		{"missing model", "expensive-model", answer("Unexpected")},
		{"multi-line", "deepseek-v4.1-flash", answer("Title\nExplanation")},
		{"too long", "deepseek-v4.1-flash", answer(strings.Repeat("界", 80))},
		{"failure", "deepseek-v4.1-flash", "error:private"},
		{"cancelled", "deepseek-v4.1-flash", answer("Unexpected")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt, _, _ := host(t, runtime.Seams{})
			gateway := titleGateway(t, tc.model, tc.response)
			var task func(context.Context)
			lifeComplete(t, rt, runtime.Request{Prompt: "Keep me", Model: gateway.model(), ScheduleTitle: func(f func(context.Context)) { task = f }})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.name == "cancelled" {
				cancel()
			}
			task(ctx)
			view, err := rt.ReadThreads(t.Context())
			if err != nil || len(view.Threads) != 1 || view.Threads[0].Title != "Keep me" || view.Threads[0].OriginalTitle != "" {
				t.Fatal(view, err)
			}
			if (tc.name == "missing model" || tc.name == "cancelled") && len(gateway.requests()) != 1 {
				t.Fatal("unexpected fallback inference")
			}
		})
	}
}
