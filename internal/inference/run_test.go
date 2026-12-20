package inference

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// --- 1. Streaming, timing and usage ---------------------------------------

func TestTextStreamsBeforeCompletion(t *testing.T) {
	gate := make(chan struct{})
	f := newFixture(t, func(s *session) {
		s.start()
		s.text("Hel")
		<-gate // completion waits until the observer has the first fragment
		s.line(wire.Line{KeepAlive: true})
		s.delta(soma.DeltaThinking, "secret reasoning")
		s.delta(soma.DeltaNotice, "notice")
		s.text("lo")
		s.done(reply("Hello", soma.StopEnd, &soma.Usage{Input: 10, Output: 5, CacheRead: 0, CacheWrite: 3, Cost: 0}), nil)
	})
	rec := &recorder{}
	var once atomic.Bool
	rec.onText = func(string) {
		if once.CompareAndSwap(false, true) {
			close(gate)
		}
	}
	ctx, _ := deadlineCtx(t, 10*time.Second)

	res, err := Run(ctx, f.config(), "say hello", rec.observe)
	if err != nil {
		t.Fatal(err)
	}

	events := rec.all()
	if events[0].Kind != EventStarted || events[0].Run != res.RunInfo {
		t.Fatalf("first event = %+v, want started with %+v", events[0], res.RunInfo)
	}
	if res.RunID == "" || res.RequestID == "" || res.RunID == res.RequestID || res.Initiator != InitiatorUser || res.Model != "test-model" || res.RunInfo.Upstream != "scripted" {
		t.Errorf("run info = %+v", res.RunInfo)
	}
	if got := rec.texts(); !slices.Equal(got, []string{"Hel", "lo"}) {
		t.Errorf("texts = %q", got)
	}
	if got := rec.states(); !slices.Equal(got, []State{StateRequesting, StateStreaming}) {
		t.Errorf("states = %v", got)
	}
	if res.Outcome != OutcomeCompleted || res.Failure != nil || res.Partial {
		t.Fatalf("result = %+v", res)
	}
	if res.Text != "Hello" || res.Unstreamed != "" {
		t.Errorf("text = %q unstreamed = %q", res.Text, res.Unstreamed)
	}
	if res.FinishReason != "stop" || res.Upstream != UpstreamReported {
		t.Errorf("finish = %q upstream = %q", res.FinishReason, res.Upstream)
	}
	if res.TimeToFirstText == nil || *res.TimeToFirstText <= 0 || *res.TimeToFirstText > res.Elapsed {
		t.Errorf("ttft = %v elapsed = %v", res.TimeToFirstText, res.Elapsed)
	}
	want := Usage{Input: 10, Output: 5, CacheRead: 0, CacheWrite: 3}
	if res.Usage == nil || *res.Usage != want {
		t.Errorf("usage = %+v, want %+v", res.Usage, want)
	}
	if pct, ok := res.Usage.CacheHitPercent(); !ok || pct != 0 {
		t.Errorf("cache hit = %d %v, want reported 0", pct, ok)
	}
	if _, posts, dispatches := f.counts(); posts != 1 || dispatches != 1 {
		t.Errorf("stream posts = %d dispatches = %d, want 1", posts, dispatches)
	}
	body := f.bodies[0]
	if body.Upstream != "scripted" || body.Request.Model != "test-model" || len(body.Request.Messages) != 1 ||
		body.Request.Messages[0].Text() != "say hello" || len(body.Request.Tools) != 0 || body.Request.SessionID != "" {
		t.Errorf("request = %+v", body)
	}
}

func TestMissingUsageIsUnknown(t *testing.T) {
	f := newFixture(t, func(s *session) {
		s.start()
		s.text("hi")
		s.done(reply("hi", soma.StopEnd, nil), nil)
	})
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := Run(ctx, f.config(), "p", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Usage != nil {
		t.Errorf("outcome = %s usage = %+v, want completed with unknown usage", res.Outcome, res.Usage)
	}
}

func TestFinalTextWithoutDeltasIsReported(t *testing.T) {
	f := newFixture(t, func(s *session) {
		s.start()
		s.done(reply("whole answer", soma.StopEnd, &soma.Usage{Input: 1, Output: 2}), nil)
	})
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := Run(ctx, f.config(), "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Text != "whole answer" || res.Unstreamed != "whole answer" {
		t.Errorf("result = %+v", res)
	}
	if len(rec.texts()) != 0 || res.TimeToFirstText != nil {
		t.Errorf("texts = %q ttft = %v, want none and unknown", rec.texts(), res.TimeToFirstText)
	}
}

// --- 2. Configuration, auth, protocol, privacy ----------------------------

func TestInvalidInputIsRejectedBeforeDispatch(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("stream must not be requested") })
	good := f.config()
	with := func(mod func(*Config)) Config { c := good; mod(&c); return c }
	ctx, _ := deadlineCtx(t, 10*time.Second)
	cases := []struct {
		name, field, prompt string
		cfg                 Config
		ctx                 context.Context
	}{
		{"empty prompt", "prompt", "", good, ctx},
		{"blank prompt", "prompt", " \n\t", good, ctx},
		{"no deadline", "deadline", "p", good, t.Context()},
		{"no endpoint", "endpoint", "p", with(func(c *Config) { c.Endpoint = "" }), ctx},
		{"remote http", "endpoint", "p", with(func(c *Config) { c.Endpoint = "http://soma.example.com" }), ctx},
		{"other scheme", "endpoint", "p", with(func(c *Config) { c.Endpoint = "ftp://127.0.0.1" }), ctx},
		{"userinfo", "endpoint", "p", with(func(c *Config) { c.Endpoint = "https://u:p@soma.example.com" }), ctx},
		{"query", "endpoint", "p", with(func(c *Config) { c.Endpoint = "https://soma.example.com/?a=b" }), ctx},
		{"not a url", "endpoint", "p", with(func(c *Config) { c.Endpoint = "soma" }), ctx},
		{"no token", "token", "p", with(func(c *Config) { c.Token = "" }), ctx},
		{"env token", "token", "p", with(func(c *Config) { c.Token = "$HOME" }), ctx},
		{"token newline", "token", "p", with(func(c *Config) { c.Token = "a\nb" }), ctx},
		{"no upstream", "upstream", "p", with(func(c *Config) { c.Upstream = " " }), ctx},
		{"no model", "model", "p", with(func(c *Config) { c.Model = "" }), ctx},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			_, err := Run(tc.ctx, tc.cfg, tc.prompt, func(Event) { called = true })
			var ie *InputError
			if !errors.As(err, &ie) || ie.Field != tc.field {
				t.Fatalf("err = %v, want input error for %s", err, tc.field)
			}
			if called {
				t.Error("observer called for a rejected request")
			}
		})
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("server saw %d requests", n)
	}
}

func TestLoopbackHTTPAndRemoteHTTPSAreAccepted(t *testing.T) {
	for _, e := range []string{"http://localhost:1", "http://127.0.0.1:1", "http://[::1]:1", "https://soma.example.com/base"} {
		if err := checkEndpoint(e); err != nil {
			t.Errorf("%s: %v", e, err)
		}
	}
}

const sentinel = "sentinel-secret-7f3a9c"

// assertNoSecret fails if the sentinel appears in anything a caller sees.
func assertNoSecret(t *testing.T, res Result, rec *recorder) {
	t.Helper()
	dump := fmt.Sprintf("%+v %#v", res, res)
	if res.Failure != nil {
		dump += res.Failure.Error()
	}
	for _, e := range rec.all() {
		dump += fmt.Sprintf("%+v", e)
	}
	if strings.Contains(dump, sentinel) {
		t.Errorf("credential leaked: %s", dump)
	}
}

func TestRejectedCredentialIsSafeAndNotDispatched(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("unauthorized stream reached the upstream") })
	cfg := f.config()
	cfg.Token = sentinel
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := Run(ctx, cfg, "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeFailed || res.Failure.Category != FailAuth || res.Upstream != UpstreamNotDispatched {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if !strings.Contains(res.Failure.Message, "token") {
		t.Errorf("message %q does not say what to check", res.Failure.Message)
	}
	assertNoSecret(t, res, rec)
}

func TestRedirectDoesNotForwardCredential(t *testing.T) {
	var leaked atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { leaked.Add(1) }))
	defer other.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path+"?token="+r.Header.Get("Authorization"), http.StatusTemporaryRedirect) //nolint:gosec // Deliberate redirect between loopback servers to test credential handling.
	}))
	defer redirect.Close()
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, err := Run(ctx, Config{Endpoint: redirect.URL, Token: sentinel, Upstream: "u", Model: "m"}, "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeFailed || res.Failure.Category != FailProtocol {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if leaked.Load() != 0 {
		t.Error("redirect target was contacted")
	}
	assertNoSecret(t, res, rec)
}

func TestIncompatibleProtocol(t *testing.T) {
	f := newFixture(t, func(s *session) {
		s.w.Header().Set(wire.HeaderProtocol, "3")
		s.w.Header().Set("Content-Type", "application/json")
		s.w.WriteHeader(http.StatusUpgradeRequired)
		s.raw(`{"provider":false,"kind":"other","status":426,"retryAfterMs":0,"message":"update the client"}`)
	})
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, _ := Run(ctx, f.config(), "p", nil)
	if res.Outcome != OutcomeFailed || res.Failure.Category != FailProtocol || res.Upstream != UpstreamNotDispatched {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if strings.Contains(res.Failure.Message, "update the client") {
		t.Error("raw provider message surfaced")
	}
}

func TestUnknownUpstreamAndModel(t *testing.T) {
	t.Run("upstream", func(t *testing.T) {
		f := newFixture(t, func(s *session) {
			writeSomaError(s.w, http.StatusNotFound, wire.Error{Kind: "other", Message: `soma: upstream "scripted" is not defined`})
		})
		ctx, _ := deadlineCtx(t, 10*time.Second)
		res, _ := Run(ctx, f.config(), "p", nil)
		if res.Outcome != OutcomeFailed || res.Failure.Category != FailNotFound || !strings.Contains(res.Failure.Message, "model") {
			t.Fatalf("result = %+v failure = %+v", res, res.Failure)
		}
	})
	t.Run("model", func(t *testing.T) {
		f := newFixture(t, func(s *session) {
			s.start()
			s.done(reply("", soma.StopError, nil), &wire.Error{Provider: true, Kind: "other", Status: 404, Message: "model test-model not found"})
		})
		ctx, _ := deadlineCtx(t, 10*time.Second)
		res, _ := Run(ctx, f.config(), "p", nil)
		if res.Outcome != OutcomeFailed || res.Failure.Category != FailNotFound || res.Upstream != UpstreamReported || res.Usage != nil {
			t.Fatalf("result = %+v failure = %+v", res, res.Failure)
		}
	})
}

func TestEphemeralRunLeavesNoFiles(t *testing.T) {
	root := t.TempDir()
	dirs := map[string]string{}
	for _, v := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "TMPDIR", "CWD"} {
		d := filepath.Join(root, v)
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
		dirs[v] = d
		if v != "CWD" {
			t.Setenv(v, d)
		}
	}
	t.Chdir(dirs["CWD"])
	f := newFixture(t, func(s *session) {
		s.start()
		s.text("ok")
		s.done(reply("ok", soma.StopEnd, &soma.Usage{Input: 1}), nil)
	})
	ctx, _ := deadlineCtx(t, 10*time.Second)
	if res, _ := Run(ctx, f.config(), "prompt", nil); res.Outcome != OutcomeCompleted {
		t.Fatalf("success run: %+v", res)
	}
	bad := f.config()
	bad.Token = sentinel
	if res, _ := Run(ctx, bad, "prompt", nil); res.Outcome != OutcomeFailed {
		t.Fatalf("failing run: %+v", res)
	}
	for name, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil || len(entries) != 0 {
			t.Errorf("%s contains %v (err %v)", name, entries, err)
		}
	}
}

// --- 3. Cancellation -------------------------------------------------------

func TestCancelBeforeDispatchSendsNothing(t *testing.T) {
	f := newFixture(t, func(_ *session) { t.Error("stream requested after cancellation") })
	ctx, cancel := deadlineCtx(t, 10*time.Second)
	cancel()
	rec := &recorder{}
	res, err := Run(ctx, f.config(), "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCancelled || res.Upstream != UpstreamNotDispatched || res.Failure != nil || res.Partial {
		t.Fatalf("result = %+v", res)
	}
	if n, _, _ := f.counts(); n != 0 {
		t.Errorf("server saw %d requests", n)
	}
	if states := rec.states(); len(states) != 0 {
		t.Errorf("states = %v", states)
	}
}

func TestCancelAfterFragmentAbortsAndKeepsPartial(t *testing.T) {
	aborted := make(chan bool, 1)
	f := newFixture(t, func(s *session) {
		s.start()
		s.text("par")
		ok := s.awaitAbort()
		aborted <- ok
		s.text("never shown")
		s.done(reply("partial", soma.StopAborted, &soma.Usage{Input: 4, Output: 2}), &wire.Error{Kind: "other", Message: "context canceled"})
	})
	ctx, cancel := deadlineCtx(t, 10*time.Second)
	rec := &recorder{onText: func(string) { cancel() }}
	res, err := Run(ctx, f.config(), "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if !<-aborted {
		t.Fatal("Soma was not asked to abort the stream")
	}
	if res.Outcome != OutcomeCancelled || res.Failure != nil {
		t.Fatalf("result = %+v", res)
	}
	if got := rec.texts(); !slices.Equal(got, []string{"par"}) {
		t.Errorf("texts = %q", got)
	}
	if got := rec.states(); !slices.Equal(got, []State{StateRequesting, StateStreaming, StateStopping}) {
		t.Errorf("states = %v", got)
	}
	if res.Text != "par" || !res.Partial || res.Unstreamed != "" {
		t.Errorf("text = %q partial = %v unstreamed = %q", res.Text, res.Partial, res.Unstreamed)
	}
	if res.Usage == nil || *res.Usage != (Usage{Input: 4, Output: 2}) || res.Upstream != UpstreamReported {
		t.Errorf("usage = %+v upstream = %s, want retained usage", res.Usage, res.Upstream)
	}
}

func TestCancelWithoutAbortReplySettlesWithinBound(t *testing.T) {
	t.Parallel()
	f := newFixture(t, func(s *session) {
		s.start()
		s.text("par")
		<-s.r.Context().Done() // never answers the abort
	})
	ctx, cancel := deadlineCtx(t, 30*time.Second)
	rec := &recorder{onText: func(string) { cancel() }}
	begin := time.Now()
	res, err := Run(ctx, f.config(), "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(begin); took > 8*time.Second {
		t.Errorf("settled after %v, want within the abort bound", took)
	}
	if res.Outcome != OutcomeCancelled || res.Usage != nil || res.Upstream != UpstreamUnknown || res.Text != "par" || !res.Partial {
		t.Fatalf("result = %+v", res)
	}
}

// --- 4. Recovery, ambiguity, failures --------------------------------------

func TestDrainThenReadyDispatchesOnce(t *testing.T) {
	var drained atomic.Bool
	f := newFixture(t, func(s *session) {
		if drained.CompareAndSwap(false, true) {
			writeSomaError(s.w, http.StatusServiceUnavailable, wire.Error{Kind: "draining", Message: "restarting"})
			return
		}
		s.start()
		s.text("back")
		s.done(reply("back", soma.StopEnd, nil), nil)
	})
	rec := &recorder{}
	ctx, _ := deadlineCtx(t, 20*time.Second)
	res, err := Run(ctx, f.config(), "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeCompleted || res.Text != "back" {
		t.Fatalf("result = %+v", res)
	}
	if got := rec.states(); !slices.Equal(got, []State{StateRequesting, StateWaiting, StateRequesting, StateStreaming}) {
		t.Errorf("states = %v", got)
	}
	if _, _, dispatches := f.counts(); dispatches != 1 {
		t.Errorf("dispatches = %d", dispatches)
	}
	if !slices.Contains(f.requests, "GET /v1/whoami") {
		t.Error("no readiness probe before resubmitting")
	}
}

func TestAmbiguousOrBrokenStreamsAreNotReplayed(t *testing.T) {
	cases := []struct {
		name     string
		script   func(s *session)
		category FailureCategory
		partial  string
	}{
		{"gateway", func(s *session) { s.w.WriteHeader(http.StatusBadGateway) }, FailUnavailable, ""},
		{"malformed", func(s *session) { s.start(); s.text("ab"); s.raw("{not json\n") }, FailTransport, "ab"},
		{"eof after text", func(s *session) { s.start(); s.text("ab") }, FailTransport, "ab"},
		{"unknown frame", func(s *session) { s.start(); s.text("ab"); s.raw(`{"surprise":true}` + "\n") }, FailTransport, "ab"},
		{"server error", func(s *session) {
			writeSomaError(s.w, http.StatusInternalServerError, wire.Error{Kind: "server", Message: "boom " + fixtureToken})
		}, FailUnavailable, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, tc.script)
			ctx, _ := deadlineCtx(t, 10*time.Second)
			res, _ := Run(ctx, f.config(), "p", nil)
			if res.Outcome != OutcomeFailed || res.Failure.Category != tc.category || res.Upstream != UpstreamUnknown || res.Usage != nil {
				t.Fatalf("result = %+v failure = %+v", res, res.Failure)
			}
			if res.Text != tc.partial || res.Partial != (tc.partial != "") {
				t.Errorf("text = %q partial = %v", res.Text, res.Partial)
			}
			if strings.Contains(res.Failure.Message, fixtureToken) || strings.Contains(res.Failure.Message, "boom") {
				t.Errorf("unsafe message %q", res.Failure.Message)
			}
			if _, posts, _ := f.counts(); posts != 1 {
				t.Errorf("stream posts = %d, want 1 (no replay)", posts)
			}
		})
	}
}

func TestQuietStreamFails(t *testing.T) {
	t.Setenv("SOMA_IDLE_TIMEOUT_MS", "200")
	f := newFixture(t, func(s *session) {
		s.start()
		s.text("a")
		<-s.r.Context().Done()
	})
	ctx, _ := deadlineCtx(t, 10*time.Second)
	res, _ := Run(ctx, f.config(), "p", nil)
	if res.Outcome != OutcomeFailed || res.Failure.Category != FailTransport || !res.Partial || res.Upstream != UpstreamUnknown {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
}

func TestDeadlineIsTimeout(t *testing.T) {
	f := newFixture(t, func(s *session) {
		s.start()
		s.text("slow")
		if s.awaitAbort() {
			s.done(reply("slow", soma.StopAborted, &soma.Usage{Input: 3}), &wire.Error{Kind: "other", Message: "aborted"})
		}
	})
	ctx, _ := deadlineCtx(t, 300*time.Millisecond)
	rec := &recorder{}
	res, err := Run(ctx, f.config(), "p", rec.observe)
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != OutcomeFailed || res.Failure.Category != FailTimeout || res.Text != "slow" || !res.Partial || res.Usage == nil {
		t.Fatalf("result = %+v failure = %+v", res, res.Failure)
	}
	if !slices.Contains(rec.states(), StateStopping) {
		t.Errorf("states = %v, want stopping", rec.states())
	}
}

func TestProviderRejectionsAndOutputLimit(t *testing.T) {
	cases := []struct {
		name     string
		script   func(s *session)
		outcome  Outcome
		category FailureCategory
	}{
		{"quota", func(s *session) {
			s.start()
			s.done(reply("", soma.StopError, nil), &wire.Error{Provider: true, Kind: "quota", Status: 429, Message: "quota"})
		}, OutcomeFailed, FailQuota},
		{"rate limit", func(s *session) {
			writeSomaError(s.w, http.StatusTooManyRequests, wire.Error{Provider: true, Kind: "rate_limit", Status: 429, Message: "slow down"})
		}, OutcomeFailed, FailRateLimit},
		{"context overflow", func(s *session) {
			s.start()
			s.done(reply("", soma.StopError, nil), &wire.Error{Provider: true, Kind: "context_overflow", Status: 400, Message: "too long"})
		}, OutcomeFailed, FailContextOverflow},
		{"tool call", func(s *session) {
			s.start()
			s.delta(soma.DeltaToolCall, "read_file")
			s.done(reply("", soma.StopToolCalls, &soma.Usage{Input: 1}), nil)
		}, OutcomeFailed, FailToolCall},
		{"output limit", func(s *session) {
			s.start()
			s.text("cut")
			s.done(reply("cut", soma.StopLength, &soma.Usage{Output: 9}), nil)
		}, OutcomeIncomplete, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			f := newFixture(t, func(s *session) {
				calls++
				if calls == 1 {
					tc.script(s)
					return
				}
				s.start()
				s.text("fresh")
				s.done(reply("fresh", soma.StopEnd, nil), nil)
			})
			rec := &recorder{}
			ctx, _ := deadlineCtx(t, 10*time.Second)
			res, _ := Run(ctx, f.config(), "p", rec.observe)
			if res.Outcome != tc.outcome {
				t.Fatalf("outcome = %s, want %s (%+v)", res.Outcome, tc.outcome, res.Failure)
			}
			if tc.category != "" && (res.Failure == nil || res.Failure.Category != tc.category) {
				t.Errorf("failure = %+v, want %s", res.Failure, tc.category)
			}
			if tc.outcome == OutcomeIncomplete && (res.FinishReason != "length" || !res.Partial || res.Usage == nil || res.Failure != nil) {
				t.Errorf("incomplete result = %+v", res)
			}
			if slices.Contains(rec.texts(), "read_file") {
				t.Error("tool payload shown as text")
			}
			fresh, _ := Run(ctx, f.config(), "p", nil)
			if fresh.Outcome != OutcomeCompleted || fresh.Text != "fresh" || fresh.RunID == res.RunID {
				t.Errorf("fresh run = %+v", fresh)
			}
		})
	}
}
