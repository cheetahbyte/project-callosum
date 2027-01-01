package rpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/core"
)

func TestAsideRepliesAtOnceAndAnswersInANotificationWhileAPromptRuns(t *testing.T) {
	s := newDriverRuntime(t)
	ready, finish := make(chan struct{}), make(chan struct{})
	var options app.Options
	s.run = func(ctx context.Context, _ core.QueuedMessage) error {
		options.Sink.Emit(core.Event{Kind: core.EvRunStart})
		close(ready)
		select {
		case <-finish:
		case <-ctx.Done():
			return ctx.Err()
		}
		options.Sink.Emit(core.Event{Kind: core.EvRunEnd})
		return nil
	}
	asked, answer := make(chan string, 1), make(chan struct{})
	s.aside = func(_ context.Context, q string) (string, core.Usage, error) {
		asked <- q
		<-answer
		return "a lightweight thread", core.Usage{Input: 5, Output: 2, Cost: 0.25}, nil
	}
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		options = o
		return s, nil
	}, nil)
	p.hello()
	id := p.request("prompt", `{"text":"work"}`)
	op := p.success(id)["operation_id"]
	p.notification("operation_started", map[string]interface{}{"operation_id": op, "kind": "prompt"})
	p.notification("event", map[string]interface{}{"operation_id": op, "kind": "run_start"})
	waitDriverSignal(t, ready)

	// The reply comes before the answer exists, so a proxy that serializes
	// requests is never held up by the side question.
	if res := p.success(p.request("aside", `{"question":"  what is a goroutine?  "}`)); res["aside_id"] != "a1" {
		t.Fatalf("aside result = %v", res)
	}
	if q := awaitDriver(t, asked); q != "what is a goroutine?" {
		t.Fatalf("seam asked %q", q)
	}
	state := p.success(p.request("state", `{}`))
	if state["running"] != true || state["operation_id"] != op {
		t.Fatalf("state while the aside waits = %v", state)
	}
	close(answer)
	wantUsage := map[string]interface{}{"input": 5.0, "output": 2.0, "cache_read": 0.0, "cache_write": 0.0, "reasoning": 0.0, "cost": 0.25}
	p.notification("aside_finished", map[string]interface{}{"aside_id": "a1", "answer": "a lightweight thread", "usage": wantUsage, "error": nil})
	state = p.success(p.request("state", `{}`))
	if state["running"] != true || state["operation_id"] != op {
		t.Fatalf("state after the aside = %v", state)
	}
	close(finish)
	p.notification("event", map[string]interface{}{"operation_id": op, "kind": "run_end"})
	p.notification("operation_finished", map[string]interface{}{"operation_id": op, "outcome": "completed"})
	p.shutdown()
}

func TestAsideFailureIsReportedInItsNotification(t *testing.T) {
	s := newDriverRuntime(t)
	s.aside = func(context.Context, string) (string, core.Usage, error) {
		return "", core.Usage{Input: 3}, errors.New("the model gave no answer")
	}
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return s, nil }, nil)
	p.hello()
	p.code(p.request("aside", `{"question":"  "}`), "invalid_params")
	p.success(p.request("aside", `{"question":"q"}`))
	f := p.notification("aside_finished", map[string]interface{}{"aside_id": "a1", "answer": ""})
	if e, _ := f["error"].(map[string]interface{}); e["code"] != "operation_failed" || f["usage"].(map[string]interface{})["input"] != 3.0 {
		t.Fatalf("aside_finished = %v", f)
	}
	p.shutdown()
}

func TestAsideIsOneAtATimeAndCancelledByItsAsideID(t *testing.T) {
	s := newDriverRuntime(t)
	started := make(chan context.Context, 4)
	release, answer := make(chan struct{}), make(chan string)
	var calls atomic.Int32
	s.aside = func(ctx context.Context, _ string) (string, core.Usage, error) {
		started <- ctx
		if calls.Add(1) == 1 {
			<-ctx.Done()
			<-release // still unwinding after its slot is freed
			return "", core.Usage{}, ctx.Err()
		}
		select {
		case a := <-answer:
			return a, core.Usage{}, nil
		case <-ctx.Done():
			return "", core.Usage{}, ctx.Err()
		}
	}
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return s, nil }, nil)
	p.hello()
	if res := p.success(p.request("aside", `{"question":"one"}`)); res["aside_id"] != "a1" {
		t.Fatalf("first aside = %v", res)
	}
	ctx1 := awaitDriver(t, started)
	p.code(p.request("aside", `{"question":"two"}`), "busy")
	p.success(p.request("aside_cancel", `{"aside_id":"a9"}`))
	if ctx1.Err() != nil {
		t.Fatal("a stale aside_cancel cancelled the side question")
	}
	p.code(p.request("aside_cancel", `{}`), "invalid_params")
	p.success(p.request("aside_cancel", `{"aside_id":"a1"}`))
	if ctx1.Err() == nil {
		t.Fatal("aside_cancel did not cancel the side question")
	}
	if res := p.success(p.request("aside", `{"question":"three"}`)); res["aside_id"] != "a2" {
		t.Fatalf("aside while the cancelled one unwinds = %v", res)
	}
	awaitDriver(t, started)
	close(release)
	f := p.notification("aside_finished", map[string]interface{}{"aside_id": "a1", "answer": ""})
	if e, _ := f["error"].(map[string]interface{}); e["code"] != "cancelled" {
		t.Fatalf("cancelled aside_finished = %v", f)
	}
	// The cancelled question's late end must not free the newer one's slot.
	p.code(p.request("aside", `{"question":"four"}`), "busy")
	answer <- "three answered"
	p.notification("aside_finished", map[string]interface{}{"aside_id": "a2", "answer": "three answered", "error": nil})
	p.shutdown()
}

func TestAsideIsCancelledAndAwaitedAtTheEnd(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, end := range []string{"shutdown", "eof"} {
		t.Run(end, func(t *testing.T) {
			s := newDriverRuntime(t)
			started, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
			s.aside = func(ctx context.Context, _ string) (string, core.Usage, error) {
				defer close(returned)
				close(started)
				<-ctx.Done()
				<-release
				return "", core.Usage{}, ctx.Err()
			}
			closed := 0
			s.close = func(context.Context, string) {
				select {
				case <-returned:
				default:
					t.Error("session closed while a side question was still running")
				}
				closed++
			}
			p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return s, nil }, nil)
			p.hello()
			p.success(p.request("aside", `{"question":"q"}`))
			waitDriverSignal(t, started)
			var shutdown int64
			if end == "shutdown" {
				shutdown = p.request("shutdown", `{}`)
			} else {
				p.in <- inputFrame{err: io.EOF}
			}
			select {
			case err := <-p.done:
				t.Fatalf("driver returned before the side question unwound: %v", err)
			case <-time.After(20 * time.Millisecond):
			}
			close(release)
			f := p.notification("aside_finished", map[string]interface{}{"aside_id": "a1"})
			if e, _ := f["error"].(map[string]interface{}); e["code"] != "cancelled" {
				t.Fatalf("aside_finished at the end = %v", f)
			}
			if shutdown != 0 {
				p.success(shutdown)
			}
			p.exit(nil)
			if closed != 1 {
				t.Fatalf("close called %d times", closed)
			}
		})
	}
}

type wireRequest struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// lineServer answers each request with the lines handle returns, written at
// once, and passes every request to reqs when it is not nil.
func lineServer(t *testing.T, reqs chan<- wireRequest, handle func(wireRequest) string) *Client {
	t.Helper()
	c2sR, c2sW := io.Pipe()
	s2cR, s2cW := io.Pipe()
	go func() {
		defer func() { _ = s2cW.Close() }()
		sc := bufio.NewScanner(c2sR)
		for sc.Scan() {
			var r wireRequest
			if json.Unmarshal(sc.Bytes(), &r) != nil {
				return
			}
			if reqs != nil {
				reqs <- r
			}
			if out := handle(r); out != "" {
				_, _ = io.WriteString(s2cW, out)
			}
		}
	}()
	cl := NewClient(s2cR, c2sW)
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

func TestClientAsideTakesTheAnswerFromItsNotificationAndKeepsItFromNotifications(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// The reply, another client's aside_finished, this question's
	// aside_finished, and a regular notification arrive in one write, so the
	// notification follows the reply before Aside can act on the reply.
	cl := lineServer(t, nil, func(r wireRequest) string {
		return fmt.Sprintf(`{"id":%d,"result":{"aside_id":"a3"}}`+"\n", r.ID) +
			`{"type":"aside_finished","aside_id":"a2","answer":"not mine","usage":{},"error":null}` + "\n" +
			`{"type":"aside_finished","aside_id":"a3","answer":"yes","usage":{"input":3,"output":1,"cache_read":2,"cache_write":0,"reasoning":0,"cost":0.5},"error":null}` + "\n" +
			`{"type":"control_changed","driver":"bot"}` + "\n"
	})
	answer, u, err := cl.Aside(ctx, "q")
	if err != nil || answer != "yes" || u != (core.Usage{Input: 3, Output: 1, CacheRead: 2, Cost: 0.5}) {
		t.Fatalf("Aside = %q, %+v, %v", answer, u, err)
	}
	if n := awaitDriver(t, cl.Notifications()); n.Type != "control_changed" {
		t.Fatalf("first notification = %+v, want control_changed: aside_finished must not be forwarded", n)
	}
	cl.mu.Lock()
	left := len(cl.asides) + len(cl.asideCalls)
	cl.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d aside waiters left after Aside returned", left)
	}
}

func TestClientAsideReportsAFailureAndAnOldServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cl := lineServer(t, nil, func(r wireRequest) string {
		return fmt.Sprintf(`{"id":%d,"result":{"aside_id":"a1"}}`+"\n", r.ID) +
			`{"type":"aside_finished","aside_id":"a1","answer":"","usage":{"input":4},"error":{"code":"operation_failed","message":"boom"}}` + "\n"
	})
	_, u, err := cl.Aside(ctx, "q")
	var rpcErr *Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "operation_failed" || u.Input != 4 {
		t.Fatalf("Aside = %+v, %v; want operation_failed with usage", u, err)
	}
	old := scriptedServer(t, func(string) ([]string, string) {
		return nil, `"error":{"code":"unknown_method","message":"Unknown method \"aside\"."}`
	})
	if _, _, err := old.Aside(ctx, "q"); !errors.Is(err, ErrAsideUnsupported) {
		t.Fatalf("Aside to an old server = %v, want ErrAsideUnsupported", err)
	}
}

func TestClientAsideCancelSendsAsideCancelForItsAsideID(t *testing.T) {
	reqs := make(chan wireRequest, 4)
	cl := lineServer(t, reqs, func(r wireRequest) string {
		if r.Method == "aside" { // never answered
			return fmt.Sprintf(`{"id":%d,"result":{"aside_id":"a7"}}`+"\n", r.ID) + `{"type":"control_changed","driver":""}` + "\n"
		}
		return fmt.Sprintf(`{"id":%d,"result":{}}`+"\n", r.ID)
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, _, err := cl.Aside(ctx, "q")
		done <- err
	}()
	if asked := awaitDriver(t, reqs); asked.Method != "aside" {
		t.Fatalf("first request = %+v", asked)
	}
	awaitDriver(t, cl.Notifications()) // the reply was read before it
	cancel()
	cancelled := awaitDriver(t, reqs)
	var params struct {
		AsideID string `json:"aside_id"`
	}
	if cancelled.Method != "aside_cancel" || json.Unmarshal(cancelled.Params, &params) != nil || params.AsideID != "a7" {
		t.Fatalf("after cancel the client sent %+v, want aside_cancel of a7", cancelled)
	}
	if err := awaitDriver(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Aside error = %v, want context.Canceled", err)
	}
	cl.mu.Lock()
	left := len(cl.asides)
	cl.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d aside waiters left after a cancelled Aside", left)
	}
}

func TestOlderDecodeIgnoresAsideFinished(t *testing.T) {
	if _, ok := decodeNotification("aside_finished", []byte(`{"type":"aside_finished","aside_id":"a1","answer":"x"}`)); ok {
		t.Fatal("decodeNotification accepted aside_finished")
	}
}
