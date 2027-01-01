package rpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/axon/internal/agent"
	"github.com/cheetahbyte/axon/internal/app"
	"github.com/cheetahbyte/axon/internal/attach"
	"github.com/cheetahbyte/axon/internal/config"
	"github.com/cheetahbyte/axon/internal/core"
	"github.com/cheetahbyte/axon/internal/session"
	_ "github.com/cheetahbyte/soma/pkg/client"
	somaconfig "github.com/cheetahbyte/soma/pkg/config"
)

type driverTest struct {
	t    *testing.T
	in   chan inputFrame
	out  chan map[string]interface{}
	done chan error
	id   int64
}

func runDriverTest(t *testing.T, open openSession, deny func(interface{}) bool) *driverTest {
	t.Helper()
	p := &driverTest{t: t, in: make(chan inputFrame, 1), out: make(chan map[string]interface{}, 128), done: make(chan error, 1)}
	go func() {
		p.done <- driveSession(t.Context(), p.in, func(f interface{}) bool {
			if deny != nil && deny(f) {
				return false
			}
			b, err := json.Marshal(f)
			var decoded map[string]interface{}
			if err != nil {
				t.Error(err)
				return false
			}
			if err := json.Unmarshal(b, &decoded); err != nil {
				t.Error(err)
				return false
			}
			select {
			case p.out <- decoded:
				return true
			default:
				t.Error("unexpected output overflow")
				return false
			}
		}, app.Options{}, open)
		close(p.out)
	}()
	return p
}

func newDriverRuntime(t *testing.T) *sessionRuntime {
	t.Helper()
	home := t.TempDir()
	t.Setenv("AXON_HOME", home)
	log := session.Create(home, t.TempDir(), "")
	model := config.ModelInfo{ID: "m1", Thinking: []string{"off", "medium"}}
	cfg := &config.Config{Root: home, Config: &somaconfig.Config{Root: home, Providers: map[string]config.ProviderConfig{
		"demo": {Name: "demo", API: "soma", APIKey: "fake", BaseURL: "http://127.0.0.1:1", Models: []config.ModelInfo{model, {ID: "m2", Thinking: []string{"off", "low"}}}},
	}}}
	return &sessionRuntime{
		Session: &app.Session{Log: log, Config: cfg, Agent: agent.New(agent.Options{Log: log}), Model: "demo/m1", Thinking: "medium", Info: model},
		close:   func(context.Context, string) {}, next: func(bool, ...string) app.Action { return app.ActDone },
		runEnded: func(error) {}, subagentWoke: func() {},
	}
}

func awaitDriver[T interface{}](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case value, ok := <-c:
		if !ok {
			t.Fatal("channel closed before expected result")
		}
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for driver")
		var zero T
		return zero
	}
}

func (p *driverTest) request(method, params string) int64 {
	p.t.Helper()
	p.id++
	select {
	case p.in <- inputFrame{request: request{ID: p.id, Method: method, Params: json.RawMessage(params)}}:
	case <-time.After(5 * time.Second):
		p.t.Fatal("driver stopped reading")
	}
	return p.id
}

func (p *driverTest) reply(id int64) map[string]interface{} {
	p.t.Helper()
	f := awaitDriver(p.t, p.out)
	if f["id"] != float64(id) {
		p.t.Fatalf("reply to %d: got %v", id, f)
	}
	return f
}

func (p *driverTest) success(id int64) map[string]interface{} {
	p.t.Helper()
	f := p.reply(id)
	if r, ok := f["result"].(map[string]interface{}); ok && f["error"] == nil {
		return r
	}
	p.t.Fatalf("reply to %d: expected success, got %v", id, f)
	return nil
}

func (p *driverTest) code(id int64, code string) {
	p.t.Helper()
	f := p.reply(id)
	if e, ok := f["error"].(map[string]interface{}); !ok || e["code"] != code || f["result"] != nil {
		p.t.Fatalf("reply to %d: expected %s, got %v", id, code, f)
	}
}

func (p *driverTest) notification(kind string, expected map[string]interface{}) map[string]interface{} {
	p.t.Helper()
	f := awaitDriver(p.t, p.out)
	if f["type"] != kind || f["id"] != nil {
		p.t.Fatalf("expected %s, got %v", kind, f)
	}
	for key, want := range expected {
		if value, exists := f[key]; !exists || !reflect.DeepEqual(value, want) {
			p.t.Fatalf("%s: expected %s = %v, got %v", kind, key, want, f)
		}
	}
	return f
}

func (p *driverTest) hello() map[string]interface{} {
	p.t.Helper()
	return p.success(p.request("hello", `{"version":1}`))
}

func (p *driverTest) exit(want error) {
	p.t.Helper()
	if err := awaitDriver(p.t, p.done); !errors.Is(err, want) {
		p.t.Fatalf("driver exit = %v, want %v", err, want)
	}
	if f, ok := <-p.out; ok {
		p.t.Fatalf("unexpected output: %v", f)
	}
}

func (p *driverTest) shutdown() {
	p.t.Helper()
	p.success(p.request("shutdown", `{}`))
	p.exit(nil)
}

func TestDriverHandshakeDoesNotOpenOnInvalidVersion(t *testing.T) {
	for _, tc := range []struct{ method, params, code string }{
		{"state", `{}`, "handshake_required"},
		{"hello", `{}`, "handshake_required"},
		{"hello", `{"version":2}`, "unsupported_version"},
	} {
		t.Run(tc.method+tc.params, func(t *testing.T) {
			p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) {
				t.Error("invalid hello opened a session")
				return nil, errors.New("unexpected open")
			}, nil)
			p.code(p.request(tc.method, tc.params), tc.code)
			if err := awaitDriver(t, p.done); err == nil {
				t.Fatal("expected fatal handshake error")
			}
		})
	}
	in := make(chan inputFrame, 2)
	in <- inputFrame{request: request{ID: 1, Method: "hello", Params: json.RawMessage(`{"version":2}`)}}
	in <- inputFrame{err: io.EOF}
	var code string
	err := driveSession(t.Context(), in, func(f interface{}) bool {
		code = f.(response).Error.Code
		return true
	}, app.Options{}, nil)
	if code != "unsupported_version" || err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("EOF hid invalid handshake: code %q, error %v", code, err)
	}
}

func TestDriverStartupEOFWaitsAndCloses(t *testing.T) {
	started, unwound, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	defer release()
	closed := 0
	p := runDriverTest(t, func(ctx context.Context, _ app.Options) (*sessionRuntime, error) {
		close(started)
		<-ctx.Done()
		close(unwound)
		<-released
		return &sessionRuntime{close: func(ctx context.Context, _ string) {
			if ctx.Err() != nil {
				t.Error("cleanup received a canceled context")
			}
			closed++
		}}, ctx.Err()
	}, nil)
	p.request("hello", `{"version":1}`)
	waitDriverSignal(t, started)
	p.in <- inputFrame{err: io.EOF}
	waitDriverSignal(t, unwound)
	select {
	case err := <-p.done:
		t.Fatalf("returned before startup unwound: %v", err)
	default:
	}
	release()
	p.exit(nil)
	if closed != 1 {
		t.Fatalf("close called %d times", closed)
	}
}

// Closed channels are signals, not protocol values.
func waitDriverSignal(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for signal")
	}
}

func TestDriverLateInputsAndDetachedEvents(t *testing.T) {
	s := newDriverRuntime(t)
	ready, finish := make(chan struct{}), make(chan struct{})
	promoted := make(chan core.QueuedMessage, 2)
	var options app.Options
	runs := 0
	s.run = func(ctx context.Context, m core.QueuedMessage) error {
		if runs++; runs > 1 { // promoted input
			promoted <- m
			options.Sink.Emit(core.Event{Kind: core.EvRunStart})
			m.FollowUp, m.PromotedFollowUp = false, m.FollowUp
			options.Sink.Emit(core.Event{Kind: core.EvDelivered, Queued: &m})
			options.Sink.Emit(core.Event{Kind: core.EvRunEnd})
			return nil
		}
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
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		options = o
		o.Sink.Emit(core.Event{Kind: core.EvNotice, Text: "startup"})
		return s, nil
	}, nil)
	id := p.request("hello", `{"version":1}`)
	p.notification("event", map[string]interface{}{"operation_id": nil, "kind": "notice"})
	p.success(id)
	id = p.request("prompt", `{"text":"hi"}`)
	op := p.success(id)["operation_id"]
	p.notification("operation_started", map[string]interface{}{"operation_id": op, "request_id": float64(id), "kind": "prompt"})
	p.notification("event", map[string]interface{}{"operation_id": op, "kind": "run_start"})
	waitDriverSignal(t, ready)
	follow := p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"last"}`, op))
	p.success(follow)
	steer := p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"first"}`, op))
	p.success(steer)
	close(finish)
	p.notification("event", map[string]interface{}{"operation_id": op, "kind": "run_end"})
	for i, req := range []int64{steer, follow} {
		m := awaitDriver(t, promoted)
		if m.RequestID != req || m.FollowUp != (i == 1) {
			t.Fatalf("promotion %d: %v", i, m)
		}
		p.notification("event", map[string]interface{}{"operation_id": op, "kind": "run_start"})
		f := p.notification("event", map[string]interface{}{"operation_id": op, "kind": "delivered"})
		data := f["data"].(map[string]interface{})
		if data["request_id"] != float64(req) || data["follow_up"] != (i == 1) {
			t.Fatalf("delivery %d: %v", i, f)
		}
		p.notification("event", map[string]interface{}{"operation_id": op, "kind": "run_end"})
	}
	p.notification("operation_finished", map[string]interface{}{"operation_id": op, "outcome": "completed", "error": nil, "undelivered_request_ids": []interface{}{}})
	options.SubagentEvent("child1", core.Event{Kind: core.EvNotice})
	p.notification("event", map[string]interface{}{"operation_id": nil, "source": "subagent", "subagent_id": "child1"})
	p.code(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)), "stale_operation")
	p.shutdown()
}

func TestDriverQuestions(t *testing.T) {
	s := newDriverRuntime(t)
	var user core.User
	answers := make(chan answer, 3)
	s.run = func(ctx context.Context, _ core.QueuedMessage) error {
		prompts := []core.Prompt{
			{Header: "Pick", Question: "Which?", Choices: []core.Choice{{Label: "First"}, {Label: "Second"}}, Multi: true},
			{Question: "Why?"}, {Question: "Again?"},
		}
		for _, prompt := range prompts {
			r, err := user.Ask(ctx, prompt)
			answers <- answer{r, err}
		}
		return nil
	}
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) { user = o.User; return s, nil }, nil)
	p.hello()
	op := p.success(p.request("prompt", `{"text":"ask me"}`))["operation_id"]
	p.notification("operation_started", map[string]interface{}{"operation_id": op})
	q1 := p.notification("question", map[string]interface{}{"operation_id": op, "multi": true})["question_id"]
	for _, invalid := range []string{`"selected":[]`, `"selected":[1,0]`, `"selected":[0,0]`, `"selected":[2]`, `"selected":[-1]`, `"selected":[0],"text":"both"`, `"text":" "`} {
		p.code(p.request("answer", fmt.Sprintf(`{"question_id":%q,%s}`, q1, invalid)), "invalid_params")
	}
	p.success(p.request("answer", fmt.Sprintf(`{"question_id":%q,"selected":[0,1]}`, q1)))
	p.notification("question_closed", map[string]interface{}{"question_id": q1, "reason": "answered"})
	if a := awaitDriver(t, answers); a.err != nil || !reflect.DeepEqual(a.reply.Selected, []int{0, 1}) {
		t.Fatalf("selection = %+v", a)
	}
	q2 := p.notification("question", map[string]interface{}{"choices": []interface{}{}})["question_id"]
	p.code(p.request("answer", fmt.Sprintf(`{"question_id":%q,"selected":[0]}`, q1)), "stale_question")
	p.code(p.request("answer", fmt.Sprintf(`{"question_id":%q,"selected":[0]}`, q2)), "invalid_params")
	p.success(p.request("answer", fmt.Sprintf(`{"question_id":%q,"text":"Keep spaces. "}`, q2)))
	p.notification("question_closed", map[string]interface{}{"question_id": q2, "reason": "answered"})
	if a := awaitDriver(t, answers); a.err != nil || a.reply.Text != "Keep spaces. " {
		t.Fatalf("text answer = %+v", a)
	}
	q3 := p.notification("question", nil)["question_id"]
	p.success(p.request("dismiss", fmt.Sprintf(`{"question_id":%q}`, q3)))
	p.notification("question_closed", map[string]interface{}{"question_id": q3, "reason": "dismissed"})
	if a := awaitDriver(t, answers); !errors.Is(a.err, core.ErrDismissed) {
		t.Fatalf("dismissal = %+v", a)
	}
	p.notification("operation_finished", map[string]interface{}{"outcome": "completed"})
	p.shutdown()
}

func TestDriverQuestionCancellationAndCleanup(t *testing.T) { //nolint:gocognit // test exercises many cases sequentially; splitting would hide shared setup and assertions
	for _, ending := range []string{"abort", "eof", "shutdown", "output_failure"} {
		t.Run(ending, func(t *testing.T) {
			s := newDriverRuntime(t)
			var user core.User
			var options app.Options
			workerWaiting, unblock, closed := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
			release := sync.OnceFunc(func() { close(unblock) })
			defer release()
			runs := 0
			s.run = func(ctx context.Context, _ core.QueuedMessage) error {
				if runs++; runs > 1 {
					t.Error("late input started after cancellation")
					return errors.New("unexpected run")
				}
				_, err := user.Ask(ctx, core.Prompt{Question: "Continue?"})
				if !errors.Is(err, context.Canceled) {
					t.Errorf("Ask returned %v", err)
				}
				close(workerWaiting)
				<-unblock
				return nil // successful return must not promote after accepted abort
			}
			s.close = func(ctx context.Context, _ string) {
				if ctx.Err() != nil {
					t.Error("cleanup received canceled context")
				}
				select {
				case <-unblock:
				default:
					t.Error("closed before the worker was allowed to unwind")
				}
				select {
				case closed <- struct{}{}:
				default:
					t.Error("closed twice")
				}
			}
			p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) {
				options, user = o, o.User
				return s, nil
			}, func(f interface{}) bool {
				if e, ok := f.(eventNotification); ending == "output_failure" && ok && e.Kind == "notice" {
					return true
				}
				return false
			})
			p.hello()
			op := p.success(p.request("prompt", `{"text":"ask"}`))["operation_id"]
			p.notification("operation_started", map[string]interface{}{"operation_id": op})
			q := p.notification("question", nil)["question_id"]
			pending := p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"queued"}`, op))
			p.success(pending)
			var shutdown int64
			switch ending {
			case "abort":
				p.success(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
			case "eof":
				p.in <- inputFrame{err: io.EOF}
			case "shutdown":
				shutdown = p.request("shutdown", `{}`)
			case "output_failure":
				options.Sink.Emit(core.Event{Kind: core.EvNotice})
			}
			if ending != "output_failure" {
				p.notification("question_closed", map[string]interface{}{"question_id": q, "reason": "cancelled"})
			}
			waitDriverSignal(t, workerWaiting)
			if ending == "abort" {
				p.success(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
				p.code(p.request("answer", fmt.Sprintf(`{"question_id":%q,"text":"too late"}`, q)), "stale_question")
				p.code(p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"too late"}`, op)), "busy")
			}
			release()
			if ending != "output_failure" {
				p.notification("operation_finished", map[string]interface{}{"outcome": "aborted", "undelivered_request_ids": []interface{}{float64(pending)}})
			}
			if shutdown != 0 {
				p.success(shutdown)
				waitDriverSignal(t, closed)
			}
			switch ending {
			case "abort":
				p.shutdown()
			case "output_failure":
				p.exit(context.Canceled)
			default:
				p.exit(nil)
			}
			if shutdown == 0 {
				waitDriverSignal(t, closed)
			}
		})
	}
}

func TestDriverSettingsAndImages(t *testing.T) {
	s := newDriverRuntime(t)
	s.Config.Settings.EnabledModels = []string{"demo/m2"}
	prompt := make(chan core.QueuedMessage, 1)
	s.run = func(_ context.Context, m core.QueuedMessage) error { prompt <- m; return nil }
	p := runDriverTest(t, func(context.Context, app.Options) (*sessionRuntime, error) { return s, nil }, nil)
	hello := p.hello()
	state := hello["state"].(map[string]interface{})
	if hello["version"] != float64(1) || state["live"] != nil || state["interrupted"] != false || state["session_id"] != s.Log.ID() || state["model"] != "demo/m1" || state["thinking"] != "medium" || state["running"] != false || state["operation_id"] != nil {
		t.Fatalf("unexpected hello state: %v", hello)
	}
	if got := p.success(p.request("models", `{}`))["models"]; !reflect.DeepEqual(got, []interface{}{"demo/m2", "demo/m1"}) {
		t.Fatalf("models = %v", got)
	}
	p.code(p.request("unknown", `{}`), "unknown_method")
	p.code(p.request("state", `{"extra":0}`), "invalid_params")
	p.code(p.request("hello", `{"version":1}`), "invalid_params")
	p.code(p.request("set_model", `{"model":"demo/no-such-model"}`), "invalid_params")
	p.code(p.request("set_model", `{"model":"no-such-provider/m1"}`), "invalid_params")
	p.code(p.request("set_thinking", `{"thinking":"high"}`), "invalid_params")
	p.code(p.request("set_read_only", `{}`), "invalid_params")
	if m := p.success(p.request("set_model", `{"model":"demo/m2"}`)); m["model"] != "demo/m2" || !reflect.DeepEqual(m["levels"], []interface{}{"off", "low"}) {
		t.Fatalf("set_model = %v", m)
	}
	if err := os.Mkdir(filepath.Join(s.Config.Root, "state.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	p.code(p.request("set_thinking", `{"thinking":"off"}`), "settings_not_saved")
	p.success(p.request("set_read_only", `{"read_only":true}`))
	state = p.success(p.request("state", `{}`))
	if state["thinking"] != "off" || state["read_only"] != true {
		t.Fatalf("state did not apply settings: %v", state)
	}
	for _, bad := range []string{`{}`, `{"text":" "}`, `{"text":null}`, `{"images":[{"name":"x"}]}`, `{"images":[{"name":"x","data":"_"}]}`, `{"images":[{"name":"x","data":"eA=="}]}`} {
		p.code(p.request("prompt", bad), "invalid_params")
	}
	const gif = `{"name":"pixel.gif","data":"R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"}`
	p.code(p.request("prompt", `{"images":[`+strings.Repeat(gif+",", attach.MaxCount)+gif+`]}`), "invalid_params")
	p.code(p.request("prompt", `{"images":[{"name":"x","data":`+fmt.Sprintf("%q", base64.StdEncoding.EncodeToString(make([]byte, (5<<20)+1)))+`}]}`), "invalid_params")
	large, err := base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	if err != nil {
		t.Fatal(err)
	}
	large = append(large, make([]byte, 6<<20)...)
	p.success(p.request("prompt", `{"images":[{"name":"large.gif","data":`+fmt.Sprintf("%q", base64.StdEncoding.EncodeToString(large))+`}]}`))
	p.notification("operation_started", nil)
	m := awaitDriver(t, prompt)
	if len(m.Images) != 1 || m.Images[0].Type != core.BlockImage || m.Images[0].MIME != "image/gif" || m.Images[0].Blob == "" {
		t.Fatalf("image prompt = %+v", m)
	}
	p.notification("operation_finished", map[string]interface{}{"outcome": "completed"})
	p.shutdown()
}

func TestDriverSchedulerAndCompaction(t *testing.T) {
	s := newDriverRuntime(t)
	var options app.Options
	var childWakes int
	var decisions int
	s.next = func(_ bool, sources ...string) app.Action {
		if !reflect.DeepEqual(sources, []string{"background", "subagent"}) {
			t.Errorf("schedule sources = %q", sources)
		}
		decisions++
		if childWakes != 0 {
			return app.ActGate
		}
		return app.ActContinue
	}
	s.subagentWoke = func() { childWakes++ }
	fail := make(chan struct{})
	s.continuation = func(ctx context.Context) error {
		select {
		case <-fail:
			return errors.New("continuation failed")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var checkUser core.User
	s.check = func(ctx context.Context) error {
		_, err := checkUser.Ask(ctx, core.Prompt{Question: "Approve check?"})
		return err
	}
	compacting := make(chan string, 1)
	s.compact = func(ctx context.Context, instructions string) error {
		compacting <- instructions
		<-ctx.Done()
		return ctx.Err()
	}
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) {
		options, checkUser = o, o.User
		return s, nil
	}, nil)
	p.hello()
	p.success(p.request("state", `{}`)) // idle never decides without a wake
	s.Agent.Inject("background", "preserve me")
	options.OnJobExit()
	op := p.notification("operation_started", map[string]interface{}{"kind": "continuation", "request_id": nil})["operation_id"]
	p.code(p.request("prompt", `{"text":"hi"}`), "busy")
	p.code(p.request("compact", `{}`), "busy")
	id := p.request("follow_up", fmt.Sprintf(`{"operation_id":%q,"text":"pending"}`, op))
	p.success(id)
	close(fail)
	p.notification("operation_finished", map[string]interface{}{"outcome": "failed", "undelivered_request_ids": []interface{}{float64(id)}})
	p.success(p.request("state", `{}`)) // failure cannot immediately retry the internal notification
	if s.Agent.QueuedFrom("background") != 1 {
		t.Fatal("failed operation removed the internal notification")
	}
	options.OnSubagent()
	op = p.notification("operation_started", map[string]interface{}{"kind": "check", "request_id": nil})["operation_id"]
	q := p.notification("question", map[string]interface{}{"operation_id": op})["question_id"]
	p.code(p.request("steer", fmt.Sprintf(`{"operation_id":%q,"text":"hi"}`, op)), "wrong_operation")
	p.success(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
	p.notification("question_closed", map[string]interface{}{"question_id": q, "reason": "cancelled"})
	p.notification("operation_finished", map[string]interface{}{"outcome": "aborted"})
	op = p.success(p.request("compact", `{"instructions":"keep"}`))["operation_id"]
	p.notification("operation_started", map[string]interface{}{"operation_id": op, "kind": "compact"})
	if got := awaitDriver(t, compacting); got != "keep" {
		t.Fatalf("compaction instructions = %q", got)
	}
	p.success(p.request("abort", fmt.Sprintf(`{"operation_id":%q}`, op)))
	p.notification("operation_finished", map[string]interface{}{"outcome": "aborted"})
	p.shutdown()
	if decisions != 2 || childWakes != 1 {
		t.Fatalf("scheduler decided %d times and saw %d child wakes", decisions, childWakes)
	}
}

func TestDriverQuestionBack(t *testing.T) {
	s := newDriverRuntime(t)
	var user core.User
	answers := make(chan answer, 2)
	s.run = func(ctx context.Context, _ core.QueuedMessage) error {
		choices := []core.Choice{{Label: "A"}, {Label: "B"}}
		prompts := []core.Prompt{
			{Question: "First?", Choices: choices},
			{Question: "Second?", Choices: choices, Multi: true, Back: true, Step: 2, Steps: 3, Prev: &core.Reply{Selected: []int{0, 1}}},
		}
		for _, prompt := range prompts {
			r, err := user.Ask(ctx, prompt)
			answers <- answer{r, err}
		}
		return nil
	}
	p := runDriverTest(t, func(_ context.Context, o app.Options) (*sessionRuntime, error) { user = o.User; return s, nil }, nil)
	p.hello()
	op := p.success(p.request("prompt", `{"text":"ask me"}`))["operation_id"]
	p.notification("operation_started", map[string]interface{}{"operation_id": op})
	f1 := p.notification("question", nil)
	for _, key := range []string{"step", "steps", "back", "previous"} {
		if _, ok := f1[key]; ok {
			t.Fatalf("first question sends %s: %v", key, f1)
		}
	}
	q1 := f1["question_id"]
	p.code(p.request("back", fmt.Sprintf(`{"question_id":%q}`, q1)), "invalid_params")
	p.success(p.request("answer", fmt.Sprintf(`{"question_id":%q,"selected":[1]}`, q1)))
	p.notification("question_closed", map[string]interface{}{"question_id": q1, "reason": "answered"})
	awaitDriver(t, answers)
	f2 := p.notification("question", map[string]interface{}{"step": float64(2), "steps": float64(3), "back": true})
	if prev, _ := f2["previous"].(map[string]interface{}); !reflect.DeepEqual(prev, map[string]interface{}{"selected": []interface{}{float64(0), float64(1)}}) {
		t.Fatalf("previous = %v", f2["previous"])
	}
	q2 := f2["question_id"]
	p.success(p.request("back", fmt.Sprintf(`{"question_id":%q}`, q2)))
	p.notification("question_closed", map[string]interface{}{"question_id": q2, "reason": "back"})
	if a := awaitDriver(t, answers); !errors.Is(a.err, core.ErrBack) {
		t.Fatalf("back = %+v", a)
	}
	p.notification("operation_finished", map[string]interface{}{"outcome": "completed"})
	p.shutdown()
}
