package agent

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/cheetahbyte/axon/internal/check"
	"slices"
	"testing"

	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
)

type queueSink func(core.Event)

func (s queueSink) Emit(e core.Event) { s(e) }

type advisoryGate struct {
	calls int
	first check.Inject
}

func (g *advisoryGate) Begin(context.Context, string) func() { return func() {} }
func (g *advisoryGate) Note([]string)                        {}
func (g *advisoryGate) Pending() bool                        { return false }
func (g *advisoryGate) Finish(context.Context, core.ToolEnv, []string) check.Inject {
	g.calls++
	if g.calls == 1 {
		return g.first
	}
	return check.Inject{}
}

type cancellingGate struct{ cancel context.CancelFunc }

func (*cancellingGate) Begin(context.Context, string) func() { return func() {} }
func (*cancellingGate) Note([]string)                        {}
func (*cancellingGate) Pending() bool                        { return true }
func (g *cancellingGate) Finish(context.Context, core.ToolEnv, []string) check.Inject {
	g.cancel()
	return check.Inject{Text: "advisory"}
}
func TestGateInjectSurvivesCancellationInFinish(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "run", true: "pending"}[late], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			g := &cancellingGate{cancel: cancel}
			a := New(Options{Log: session.Create(t.TempDir(), t.TempDir(), ""), Provider: &scriptProvider{}, Gate: g})
			var err error
			if late {
				a.gateWaits = true
				err = a.FinishPending(ctx)
			} else {
				err = a.Run(ctx, userMessage("go"))
			}
			if !errors.Is(err, context.Canceled) || a.Queued() != 1 {
				t.Fatalf("err %v queued %d", err, a.Queued())
			}
		})
	}
}

type errorProvider struct{}

func (errorProvider) Stream(context.Context, core.Request, func(core.Delta)) (core.Message, error) {
	return core.Message{}, context.Canceled
}
func TestGateAdvisoryDeliveredCallback(t *testing.T) {
	log := session.Create(t.TempDir(), t.TempDir(), "")
	called := 0
	g := &advisoryGate{}
	g.first = check.Inject{Text: "adv", Delivered: func() {
		called++
		data, err := os.ReadFile(log.Path())
		if err != nil || !strings.Contains(string(data), `"source":"check"`) || !strings.Contains(string(data), `"text":"adv"`) {
			t.Errorf("callback before saved entry: %v %s", err, data)
		}
	}}
	a := New(Options{Log: log, Provider: &scriptProvider{}, Gate: g})
	if err := a.Run(context.Background(), userMessage("go")); err != nil || called != 1 {
		t.Fatalf("err %v called %d", err, called)
	}
}
func TestExpiredGateMessageIsDropped(t *testing.T) {
	log := session.Create(t.TempDir(), t.TempDir(), "")
	a := New(Options{Log: log, Provider: &scriptProvider{}})
	a.injectGate(check.Inject{Text: "adv", Expired: func() bool { return true }})
	if err := a.Run(context.Background(), userMessage("go")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log.Path())
	if err != nil || strings.Contains(string(data), `"text":"adv"`) || a.Queued() != 0 {
		t.Fatalf("log %s queued %d err %v", data, a.Queued(), err)
	}
}
func TestRunEndingBeforeGateNeverFinishes(t *testing.T) {
	g := &advisoryGate{}
	log := session.Create(t.TempDir(), t.TempDir(), "")
	a := New(Options{Log: log, Provider: errorProvider{}, Gate: g})
	if err := a.Run(context.Background(), userMessage("go")); err == nil || g.calls != 0 {
		t.Fatalf("err %v calls %d", err, g.calls)
	}
}

func TestQueuedDelivery(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, late := range []bool{false, true} {
		name := "in run"
		if late {
			name = "fresh run"
		}
		t.Run(name, func(t *testing.T) {
			log := session.Create(t.TempDir(), t.TempDir(), "")
			input := core.QueuedMessage{Text: "queued", Display: "original", FollowUp: true, RequestID: 42}
			delivered := 0
			a := New(Options{Log: log, Provider: noticeProvider{}, Sink: queueSink(func(e core.Event) {
				if e.Kind != core.EvDelivered {
					return
				}
				delivered++
				q := e.Queued
				if q.RequestID != input.RequestID || q.Display != input.Display || q.Text != input.Text || !q.FollowUp && !q.PromotedFollowUp {
					t.Errorf("delivered %+v, want original queued input", q)
				}
				msgs := log.Messages()
				if len(msgs) == 0 || msgs[len(msgs)-1].Text() != input.Text {
					t.Error("delivery emitted before queued input was appended")
				}
			})})
			var err error
			if late {
				err = a.RunQueued(context.Background(), input)
			} else {
				a.Enqueue(input)
				err = a.Run(context.Background(), userMessage("initial"))
			}
			if err != nil || delivered != 1 {
				t.Fatalf("run error = %v, delivered %d times", err, delivered)
			}
		})
	}
}

func TestCanceledSteeringBatchLeavesUndeliveredInputsInOrder(t *testing.T) {
	log := session.Create(t.TempDir(), t.TempDir(), "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var a *Agent
	a = New(Options{Log: log, Provider: noticeProvider{}, Sink: queueSink(func(e core.Event) {
		if e.Kind == core.EvDelivered && e.Queued.Text == "first steer" {
			a.Steer("new steer")
			a.FollowUp("new follow-up")
			cancel()
		}
	})})
	a.Steer("first steer")
	a.FollowUp("first follow-up")
	a.Steer("second steer")
	a.FollowUp("second follow-up")
	a.Steer("third steer")

	if err := a.Run(ctx, userMessage("initial")); !errors.Is(err, context.Canceled) {
		t.Errorf("Run error = %v, want context.Canceled", err)
	}
	var committed []string
	for _, msg := range log.Messages() {
		if msg.Role == core.RoleUser {
			committed = append(committed, msg.Text())
		}
	}
	if want := []string{"initial", "first steer"}; !slices.Equal(committed, want) {
		t.Errorf("committed user messages = %q, want %q", committed, want)
	}
	type input struct {
		text     string
		followUp bool
	}
	var undelivered []input
	for _, q := range a.TakeQueued() {
		undelivered = append(undelivered, input{q.Text, q.FollowUp})
	}
	want := []input{
		{"second steer", false}, {"third steer", false}, {"new steer", false},
		{"first follow-up", true}, {"second follow-up", true}, {"new follow-up", true},
	}
	if !slices.Equal(undelivered, want) {
		t.Errorf("undelivered inputs = %+v, want %+v", undelivered, want)
	}
}

func TestRunQueuedCanceledBeforeAppend(t *testing.T) {
	log := session.Create(t.TempDir(), t.TempDir(), "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a := New(Options{Log: log, Provider: noticeProvider{}, Sink: queueSink(func(e core.Event) {
		if e.Kind == core.EvDelivered {
			t.Error("canceled input was delivered")
		}
	})})
	if err := a.RunQueued(ctx, core.QueuedMessage{Text: "queued", RequestID: 42}); !errors.Is(err, context.Canceled) {
		t.Errorf("RunQueued error = %v, want context.Canceled", err)
	}
	if len(log.Messages()) != 0 {
		t.Error("canceled input was appended")
	}
}
