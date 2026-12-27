package runtime_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

type webhookListener struct {
	address string
	stop    context.CancelFunc
	done    chan struct{}
	err     error
}

func (l *webhookListener) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-l.done:
		return l.err
	case <-time.After(20 * time.Second):
		t.Fatal("the listener did not stop")
		return nil
	}
}

func listenWebhooks(t *testing.T, rt *runtime.Runtime, opt runtime.EventOptions) *webhookListener {
	t.Helper()
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	l := &webhookListener{stop: stop, done: make(chan struct{})}
	ready := make(chan string, 1)
	go func() {
		defer close(l.done)
		l.err = rt.ServeWebhooks(ctx, "127.0.0.1:0", []runtime.WebhookSource{ciSource}, opt, func(address string) { ready <- address })
	}()
	t.Cleanup(func() {
		stop()
		_ = l.wait(t)
	})
	select {
	case l.address = <-ready:
	case <-l.done:
		t.Fatalf("listen = %v", l.err)
	}
	return l
}

func webhookHTTP(ctx context.Context, t *testing.T, address, path string, signed runtime.WebhookRequest) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+address+path, strings.NewReader(string(signed.Body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Callosum-Timestamp", signed.Timestamp)
	req.Header.Set("X-Callosum-Signature", signed.Signature)
	return req
}

func sendWebhook(req *http.Request) (status int, body string, err error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	content, err := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(content)), err
}

func postEvent(t *testing.T, address string, fields map[string]string) (status int, body string) {
	t.Helper()
	status, body, err := sendWebhook(webhookHTTP(deadline(t), t, address, "/events/ci", signedWebhook(t, eventSecret, time.Now(), fields)))
	if err != nil {
		t.Fatal(err)
	}
	return status, body
}

func wantResponse(t *testing.T, step string, status int, body string, wantStatus int, wantBody string) {
	t.Helper()
	if status != wantStatus || body != wantBody {
		t.Fatalf("%s = %d %s, want %d %s", step, status, body, wantStatus, wantBody)
	}
}

func receive[T any](t *testing.T, from <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-from:
		return v
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func TestWebhookListenerRunsASignedEventOnceAndTheAnswerSurvivesRestart(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	r := assign(t, rt, createAssistant(t, rt, "ada").ID, "investigate failed builds")
	addEventRule(t, rt, r.ID, "main")
	gateway := newScripted(t, func(int, wire.Request) string { return answer("private finding") })
	first := listenWebhooks(t, rt, runtime.EventOptions{Model: gateway.model()})

	status, body := postEvent(t, first.address, buildFailed("build-7", "lint failed"))
	wantResponse(t, "delivery", status, body, http.StatusOK, `{"dispositions":["started"]}`)
	status, body = postEvent(t, first.address, buildFailed("build-7", "tests failed"))
	wantResponse(t, "changed payload", status, body, http.StatusConflict, `{"dispositions":["refused"],"error":"event_changed"}`)
	other := buildFailed("build-8", "lint failed")
	other["subject"] = "release"
	status, body = postEvent(t, first.address, other)
	wantResponse(t, "unmatched", status, body, http.StatusOK, `{"dispositions":["unmatched"]}`)
	first.stop()
	if err := first.wait(t); err != nil {
		t.Fatalf("stop = %v", err)
	}

	later := reopen(dataDir, workspace)
	second := listenWebhooks(t, later, runtime.EventOptions{Model: gateway.model()})
	status, body = postEvent(t, second.address, buildFailed("build-7", "lint failed"))
	wantResponse(t, "redelivery after restart", status, body, http.StatusOK, `{"dispositions":["duplicate"]}`)
	if n := len(gateway.requests()); n != 1 {
		t.Fatalf("requests = %d, want 1", n)
	}
	listed := deliveries(t, later)
	if len(listed) != 4 {
		t.Fatalf("deliveries = %+v, want 4", listed)
	}
	turns, err := later.Turns(t.Context(), listed[3].ConversationID)
	if err != nil || len(turns) != 1 || turns[0].Answer != "private finding" {
		t.Fatalf("saved answer = %+v, %v", turns, err)
	}
}

func TestWebhookSenderDisconnectDoesNotCancelTheRun(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	r := assign(t, rt, createAssistant(t, rt, "ada").ID, "investigate failed builds")
	addEventRule(t, rt, r.ID, "")
	asked, gate := make(chan struct{}, 1), make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	gateway := newScripted(t, func(int, wire.Request) string {
		asked <- struct{}{}
		<-gate
		return answer("finished without its sender")
	})
	t.Cleanup(release)
	completed := make(chan string, 1)
	l := listenWebhooks(t, rt, runtime.EventOptions{Model: gateway.model()})

	ctx, disconnect := context.WithCancel(deadline(t))
	defer disconnect()
	req := webhookHTTP(ctx, t, l.address, "/events/ci", signedWebhook(t, eventSecret, time.Now(), buildFailed("build-7", "lint failed")))
	sent := make(chan error, 1)
	go func() {
		_, _, err := sendWebhook(req)
		sent <- err
	}()
	receive(t, asked, "the model request")
	disconnect()
	if err := receive(t, sent, "the disconnect"); !errors.Is(err, context.Canceled) {
		t.Fatalf("send = %v, want a cancelled request", err)
	}
	status, body := postEvent(t, l.address, buildFailed("build-7", "lint failed"))
	wantResponse(t, "redelivery during the run", status, body, http.StatusOK, `{"dispositions":["duplicate"]}`)
	started := deliveries(t, rt)[1]
	release()

	go func() {
		for ctx := deadline(t); ctx.Err() == nil; time.Sleep(10 * time.Millisecond) {
			if turns, err := rt.Turns(ctx, started.ConversationID); err == nil && len(turns) == 1 && turns[0].Answer != "" {
				completed <- turns[0].Outcome + ": " + turns[0].Answer
				return
			}
		}
	}()
	if got := receive(t, completed, "the saved answer"); got != "completed: finished without its sender" {
		t.Fatalf("result = %q", got)
	}
}

func TestStoppingTheWebhookListenerCancelsItsRunAndReplaysNothing(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	a := createAssistant(t, rt, "ada")
	addEventRule(t, rt, assign(t, rt, a.ID, "investigate failed builds").ID, "")
	asked, gate := make(chan struct{}, 1), make(chan struct{})
	gateway := newScripted(t, func(int, wire.Request) string {
		asked <- struct{}{}
		<-gate
		return answer("too late")
	})
	t.Cleanup(func() { close(gate) })
	l := listenWebhooks(t, rt, runtime.EventOptions{Model: gateway.model()})
	req := webhookHTTP(deadline(t), t, l.address, "/events/ci", signedWebhook(t, eventSecret, time.Now(), buildFailed("build-7", "lint failed")))
	sent := make(chan struct{})
	go func() {
		defer close(sent)
		_, _, _ = sendWebhook(req)
	}()
	receive(t, asked, "the model request")
	l.stop()
	if err := l.wait(t); err != nil {
		t.Fatalf("stop = %v", err)
	}
	receive(t, sent, "the sender")
	work := inspectAssistant(t, rt, a.ID).Responsibilities[0].Work
	if len(work) != 1 || work[0].Live || work[0].Outcome != "cancelled" {
		t.Fatalf("work after stop = %+v, want one cancelled run", work)
	}
	if conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(t.Context(), "tcp", l.address); err == nil {
		_ = conn.Close()
		t.Fatal("the stopped listener still accepts connections")
	}

	later := reopen(dataDir, workspace)
	second := listenWebhooks(t, later, runtime.EventOptions{Model: gateway.model()})
	status, body := postEvent(t, second.address, buildFailed("build-7", "lint failed"))
	wantResponse(t, "redelivery", status, body, http.StatusOK, `{"dispositions":["duplicate"]}`)
	if n, listed := len(gateway.requests()), deliveries(t, later); n != 1 || len(listed) != 2 || listed[1].Disposition != runtime.EventStarted {
		t.Fatalf("after restart: %d requests, deliveries %+v", n, listed)
	}
}

func TestWebhookListenerRefusesInvalidRequestsWithoutRecordingOrLeaking(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	addEventRule(t, rt, assign(t, rt, createAssistant(t, rt, "ada").ID, "investigate failed builds").ID, "")
	gateway := done(t)
	l := listenWebhooks(t, rt, runtime.EventOptions{Model: gateway.model()})
	const private = "private-build-detail"
	fields := func(key, value string) map[string]string {
		out := buildFailed("build-7", private)
		if key != "" {
			out[key] = value
		}
		return out
	}
	now := time.Now()
	valid := signedWebhook(t, eventSecret, now, fields("", ""))
	tampered := valid
	tampered.Body = []byte(strings.Replace(string(valid.Body), "main", "prod", 1))
	for name, tc := range map[string]struct {
		path    string
		request runtime.WebhookRequest
		change  func(*http.Request)
		status  int
		code    string
	}{
		"unknown source":        {path: "/events/other", request: valid, status: http.StatusNotFound, code: "not_found"},
		"reserved source":       {path: "/events/job", request: valid, status: http.StatusNotFound, code: "not_found"},
		"no source":             {path: "/events/", request: valid, status: http.StatusNotFound, code: "not_found"},
		"nested path":           {path: "/events/ci/more", request: valid, status: http.StatusNotFound, code: "not_found"},
		"other path":            {path: "/ci", request: valid, status: http.StatusNotFound, code: "not_found"},
		"other method":          {request: valid, change: func(r *http.Request) { r.Method = http.MethodPut }, status: http.StatusMethodNotAllowed, code: "method_not_allowed"},
		"unsigned":              {request: valid, change: func(r *http.Request) { r.Header.Del("X-Callosum-Signature") }, status: http.StatusUnauthorized, code: "unauthorized"},
		"no timestamp":          {request: valid, change: func(r *http.Request) { r.Header.Del("X-Callosum-Timestamp") }, status: http.StatusUnauthorized, code: "unauthorized"},
		"two signatures":        {request: valid, change: func(r *http.Request) { r.Header.Add("X-Callosum-Signature", "00") }, status: http.StatusUnauthorized, code: "unauthorized"},
		"wrong secret":          {request: signedWebhook(t, "another-secret-0123456789", now, fields("", "")), status: http.StatusUnauthorized, code: "unauthorized"},
		"tampered":              {request: tampered, status: http.StatusUnauthorized, code: "unauthorized"},
		"stale":                 {request: signedWebhook(t, eventSecret, now.Add(-6*time.Minute), fields("", "")), status: http.StatusUnauthorized, code: "unauthorized"},
		"future":                {request: signedWebhook(t, eventSecret, now.Add(6*time.Minute), fields("", "")), status: http.StatusUnauthorized, code: "unauthorized"},
		"oversized":             {request: signedWebhook(t, eventSecret, now, fields("summary", strings.Repeat("x", runtime.MaxWebhookBody))), status: http.StatusRequestEntityTooLarge, code: "too_large"},
		"oversized chunked":     {request: signedWebhook(t, eventSecret, now, fields("summary", strings.Repeat("x", runtime.MaxWebhookBody))), change: func(r *http.Request) { r.ContentLength = -1 }, status: http.StatusRequestEntityTooLarge, code: "too_large"},
		"other kind":            {request: signedWebhook(t, eventSecret, now, fields("kind", "build.passed")), status: http.StatusBadRequest, code: "invalid_event"},
		"conflicting source":    {request: signedWebhook(t, eventSecret, now, fields("source", "other")), status: http.StatusBadRequest, code: "invalid_event"},
		"conflicting workspace": {request: signedWebhook(t, eventSecret, now, fields("workspace", "/elsewhere")), status: http.StatusBadRequest, code: "invalid_event"},
	} {
		t.Run(name, func(t *testing.T) {
			path := tc.path
			if path == "" {
				path = "/events/ci"
			}
			req := webhookHTTP(deadline(t), t, l.address, path, tc.request)
			if tc.change != nil {
				tc.change(req)
			}
			status, body, err := sendWebhook(req)
			if err != nil || status != tc.status || body != `{"error":"`+tc.code+`"}` {
				t.Errorf("response = %d %s, %v; want %d %s", status, body, err, tc.status, tc.code)
			}
		})
	}
	if got := deliveries(t, rt); len(got) != 0 || len(gateway.requests()) != 0 {
		t.Fatalf("refusals recorded %+v and sent %d requests", got, len(gateway.requests()))
	}
}

func TestWebhookListenerRefusesUnsafeConfiguration(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	occupied, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = occupied.Close() })
	good := []runtime.WebhookSource{ciSource}
	secret := []byte(eventSecret)
	for name, tc := range map[string]struct {
		address string
		sources []runtime.WebhookSource
		input   bool
	}{
		"empty address":    {"", good, true},
		"port only":        {":0", good, true},
		"host name":        {"localhost:0", good, true},
		"all interfaces":   {"0.0.0.0:0", good, true},
		"all IPv6":         {"[::]:0", good, true},
		"network address":  {"192.0.2.1:0", good, true},
		"no port":          {"127.0.0.1", good, true},
		"occupied address": {occupied.Addr().String(), good, false},
		"no sources":       {"127.0.0.1:0", nil, true},
		"short secret":     {"127.0.0.1:0", []runtime.WebhookSource{{Name: "ci", Secret: []byte("short-secret")}}, true},
		"reserved source":  {"127.0.0.1:0", []runtime.WebhookSource{{Name: "job", Secret: secret}}, true},
		"source path":      {"127.0.0.1:0", []runtime.WebhookSource{{Name: "ci/main", Secret: secret}}, true},
		"repeated source":  {"127.0.0.1:0", []runtime.WebhookSource{ciSource, {Name: "ci", Secret: []byte("another-secret-0123456789")}}, true},
		"shared secret":    {"127.0.0.1:0", []runtime.WebhookSource{ciSource, {Name: "deploy", Secret: secret}}, true},
		"equivalent key":   {"127.0.0.1:0", []runtime.WebhookSource{ciSource, {Name: "deploy", Secret: []byte(eventSecret + "\x00")}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(deadline(t))
			defer cancel()
			serveErr := rt.ServeWebhooks(ctx, tc.address, tc.sources, runtime.EventOptions{}, func(address string) {
				t.Errorf("listening on %s", address)
				cancel()
			})
			_, input := errors.AsType[*inference.InputError](serveErr)
			if serveErr == nil || input != tc.input || strings.Contains(serveErr.Error(), "secret-") {
				t.Errorf("serve = %v, input error = %t, want %t", serveErr, input, tc.input)
			}
		})
	}
}

func TestWebhookListenerBoundsConnectionsAndRecovers(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	l := listenWebhooks(t, rt, runtime.EventOptions{Model: done(t).model()})
	const dialed = 80
	var idle []net.Conn
	for range dialed {
		conn, err := (&net.Dialer{}).DialContext(deadline(t), "tcp", l.address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		idle = append(idle, conn)
	}
	held := 0
	for _, conn := range idle {
		_ = conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
		_, err := conn.Read(make([]byte, 1))
		if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
			held++
		}
	}
	if held == 0 || held > dialed/2 {
		t.Fatalf("held connections = %d of %d, want a bounded number", held, dialed)
	}
	for _, conn := range idle {
		_ = conn.Close()
	}
	signed := signedWebhook(t, eventSecret, time.Now(), buildFailed("build-7", "lint failed"))
	for ctx := deadline(t); ; time.Sleep(10 * time.Millisecond) {
		status, body, err := sendWebhook(webhookHTTP(ctx, t, l.address, "/events/ci", signed))
		if err == nil {
			wantResponse(t, "delivery after overload", status, body, http.StatusOK, `{"dispositions":["unmatched"]}`)
			return
		}
		if ctx.Err() != nil {
			t.Fatalf("the listener did not recover: %v", err)
		}
	}
}
