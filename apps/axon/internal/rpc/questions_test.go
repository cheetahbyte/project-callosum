package rpc

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

func TestQuestionStateAttachRestoresFullOpenFrame(t *testing.T) {
	s := newDriverRuntime(t)
	var user core.User
	answered, release := make(chan answer, 1), make(chan struct{})
	defer close(release)
	s.run = func(ctx context.Context, _ core.QueuedMessage) error {
		r, err := user.Ask(ctx, core.Prompt{Header: "Pick", Question: "Which options?", Choices: []core.Choice{{Label: "One", Description: "First"}, {Label: "Two", Description: "Second"}}, Multi: true, Back: true, Step: 2, Steps: 3, Prev: &core.Reply{Selected: []int{1}, Text: "draft", Notes: map[int]string{1: "note"}}})
		answered <- answer{r, err}
		<-release
		return err
	}
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) { user = o.User; return s, nil }, nil)
	if got := p.hello()["state"].(map[string]any)["pending_questions"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatalf("idle questions = %v", got)
	}
	p.success(p.request("prompt", `{"text":"ask"}`))
	p.notification("operation_started", nil)
	frame := p.notification("question", nil)
	// The attaching client did not receive the question event; only this state.
	state := p.success(p.request("state", `{}`))
	if got := state["pending_questions"]; !reflect.DeepEqual(got, []any{frame}) {
		t.Fatalf("snapshot = %#v, want full frame %#v", got, frame)
	}
	id := frame["question_id"]
	p.success(p.request("answer", fmt.Sprintf(`{"question_id":%q,"selected":[0,1]}`, id)))
	p.notification("question_closed", map[string]any{"question_id": id, "reason": "answered"})
	if a := awaitDriver(t, answered); a.err != nil || !reflect.DeepEqual(a.reply, core.Reply{Selected: []int{0, 1}}) {
		t.Fatalf("answer = %+v", a)
	}
	if got := p.success(p.request("state", `{}`))["pending_questions"]; !reflect.DeepEqual(got, []any{}) {
		t.Fatalf("closed questions = %v", got)
	}
	// Let shutdown cancel the still-running operation without blocking its worker.
	release <- struct{}{}
	p.notification("operation_finished", nil)
	p.shutdown()
}

func TestQuestionLostAcknowledgmentReplayLeavesLaterQuestionOpen(t *testing.T) {
	s := newDriverRuntime(t)
	var user core.User
	answers := make(chan answer, 2)
	s.run = func(ctx context.Context, _ core.QueuedMessage) error {
		for range 2 {
			r, err := user.Ask(ctx, core.Prompt{Question: "Pick", Choices: []core.Choice{{Label: "One"}, {Label: "Two"}}, Multi: true})
			answers <- answer{r, err}
			if err != nil {
				return err
			}
		}
		return nil
	}
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) { user = o.User; return s, nil }, nil)
	p.hello()
	p.success(p.request("prompt", `{"text":"ask twice"}`))
	p.notification("operation_started", nil)
	q1 := p.notification("question", nil)["question_id"]
	params := fmt.Sprintf(`{"question_id":%q,"selected":[0,1]}`, q1)
	// Drop the acknowledgment at the client boundary, not the driver's output:
	// a broken driver output terminates the session rather than reattaching it.
	p.reply(p.request("answer", params))
	p.notification("question_closed", map[string]any{"question_id": q1, "reason": "answered"})
	if a := awaitDriver(t, answers); a.err != nil || !reflect.DeepEqual(a.reply.Selected, []int{0, 1}) {
		t.Fatalf("first answer = %+v", a)
	}
	second := p.notification("question", nil)
	replay := p.success(p.request("answer", fmt.Sprintf(`{ "selected": [0,1], "question_id": %q }`, q1)))
	if !reflect.DeepEqual(replay, map[string]any{"question_id": q1, "reason": "answered", "duplicate": true}) {
		t.Fatalf("replay = %v", replay)
	}
	for _, method := range []string{"answer", "dismiss", "back"} {
		body := fmt.Sprintf(`{"question_id":%q}`, q1)
		if method == "answer" {
			body = fmt.Sprintf(`{"question_id":%q,"selected":[1]}`, q1)
		}
		err := p.reply(p.request(method, body))["error"].(map[string]any)
		if err["code"] != "stale_question" || err["reason"] != "answered" {
			t.Fatalf("conflict = %v", err)
		}
	}
	if got := p.success(p.request("state", `{}`))["pending_questions"]; !reflect.DeepEqual(got, []any{second}) {
		t.Fatalf("replay changed later question: %v", got)
	}
	q2 := second["question_id"]
	p.success(p.request("answer", fmt.Sprintf(`{"question_id":%q,"selected":[1]}`, q2)))
	p.notification("question_closed", map[string]any{"question_id": q2})
	if a := awaitDriver(t, answers); a.err != nil || !reflect.DeepEqual(a.reply.Selected, []int{1}) {
		t.Fatalf("later answer = %+v", a)
	}
	p.notification("operation_finished", nil)
	// Receipts remain useful after their operation has finished.
	if got := p.success(p.request("answer", params)); got["duplicate"] != true {
		t.Fatalf("settled replay = %v", got)
	}
	p.shutdown()
}

func TestQuestionCancelledReceiptRejectsLateAnswer(t *testing.T) {
	s := newDriverRuntime(t)
	var user core.User
	cancels := make(chan context.CancelFunc, 1)
	s.run = func(ctx context.Context, _ core.QueuedMessage) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		cancels <- cancel
		_, err := user.Ask(ctx, core.Prompt{Question: "Cancelled"})
		return err
	}
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) { user = o.User; return s, nil }, nil)
	p.hello()
	unknown := p.reply(p.request("answer", `{"question_id":"missing","text":"hi"}`))["error"].(map[string]any)
	if unknown["code"] != "stale_question" || unknown["reason"] != "unknown" {
		t.Fatalf("unknown = %v", unknown)
	}
	p.success(p.request("prompt", `{"text":"ask"}`))
	p.notification("operation_started", nil)
	id := p.notification("question", nil)["question_id"]
	awaitDriver(t, cancels)()
	p.notification("question_closed", map[string]any{"reason": "cancelled"})
	p.notification("operation_finished", nil)
	for _, method := range []string{"answer", "dismiss"} {
		body := fmt.Sprintf(`{"question_id":%q}`, id)
		if method == "answer" {
			body = fmt.Sprintf(`{"question_id":%q,"text":"late"}`, id)
		}
		got := p.reply(p.request(method, body))["error"].(map[string]any)
		if got["code"] != "stale_question" || got["reason"] != "cancelled" {
			t.Fatalf("late resolution = %v", got)
		}
	}
	p.shutdown()
}

func TestQuestionFirstResolutionReasonsSurviveClosure(t *testing.T) {
	for _, tc := range []struct{ method, extra, reason string }{
		{"answer", `,"text":"keep spaces "`, "answered"},
		{"dismiss", "", "dismissed"},
		{"back", `,"selected":[0],"text":"draft"`, "back"},
	} {
		t.Run(tc.method, func(t *testing.T) {
			s := newDriverRuntime(t)
			var user core.User
			s.run = func(ctx context.Context, _ core.QueuedMessage) error {
				_, _ = user.Ask(ctx, core.Prompt{Question: "Choose", Back: true, Choices: []core.Choice{{Label: "One"}}})
				return nil
			}
			p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) { user = o.User; return s, nil }, nil)
			p.hello()
			p.success(p.request("prompt", `{"text":"ask"}`))
			p.notification("operation_started", nil)
			id := p.notification("question", nil)["question_id"]
			body := fmt.Sprintf(`{"question_id":%q%s}`, id, tc.extra)
			result := p.success(p.request(tc.method, body))
			if result["reason"] != tc.reason || result["duplicate"] != false {
				t.Fatalf("first resolution = %v", result)
			}
			p.notification("question_closed", map[string]any{"reason": tc.reason})
			p.notification("operation_finished", nil)
			if got := p.success(p.request(tc.method, body)); got["duplicate"] != true {
				t.Fatalf("retry = %v", got)
			}
			conflict := p.reply(p.request("answer", fmt.Sprintf(`{"question_id":%q,"text":"different"}`, id)))["error"].(map[string]any)
			if conflict["code"] != "stale_question" || conflict["reason"] != tc.reason {
				t.Fatalf("conflict = %v", conflict)
			}
			p.shutdown()
		})
	}
}
