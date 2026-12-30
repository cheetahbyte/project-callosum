//go:build darwin || linux

package hosted_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

func TestBrowserContinuesHostedConversationAndReconnects(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.answer("First answer.")
			return
		}
		if n == 1 && s.wait(gate) {
			s.answer("Browser answer.")
		}
	})
	e.serve(e.runtime(runtime.Seams{}))
	c := client.New(e.path)
	defer c.CloseIdleConnections()
	first := start(ctx, t, c, "first", "begin offline")
	collectAll(ctx, t, c, first.RunID, client.Latest())
	b := browser(t, c, strings.Repeat("ba", 32))
	path := "/api/conversations/" + first.ConversationID
	snap := browserCall[wire.Snapshot](t, b, http.MethodGet, path, nil, http.StatusOK)
	if snap.RunID != first.RunID || snap.Status != wire.StatusEnded || snap.Text != "First answer." {
		t.Fatalf("view before continuing = %+v", snap)
	}
	next := wire.StartRequest{RequestID: "from-browser", ConversationID: first.ConversationID, Prompt: "continue offline"}
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/continue", &next, http.StatusBadRequest)
	next.ExpectedRunID = snap.RunID
	second := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/continue", &next, http.StatusCreated).Run
	if second.ConversationID != first.ConversationID || second.RunID == first.RunID || second.RunID == "" {
		t.Fatalf("browser continuation = %+v", second)
	}
	if err := b.server.Close(); err != nil {
		t.Fatal(err)
	}
	b = browser(t, c, strings.Repeat("ab", 32))
	snap = browserCall[wire.Snapshot](t, b, http.MethodGet, path, nil, http.StatusOK)
	if snap.RunID != second.RunID || snap.Status != wire.StatusActive {
		t.Fatalf("reconnected view = %+v", snap)
	}
	release(ctx, t, gate)
	collectAll(ctx, t, c, second.RunID, client.Latest())
	snap = browserCall[wire.Snapshot](t, b, http.MethodGet, path, nil, http.StatusOK)
	if snap.RunID != second.RunID || snap.Status != wire.StatusEnded || snap.Text != "Browser answer." {
		t.Fatalf("ended view = %+v", snap)
	}
	next.RequestID = "old-view"
	rejected := browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/continue", &next, http.StatusConflict)
	if rejected.Error.Code != wire.CodeStaleRevision {
		t.Fatalf("old view = %+v", rejected)
	}
	e.wantModelRequests(2)
}

type webClient struct {
	server *web.Server
	http   *http.Client
	token  string
}

func browser(t *testing.T, c *client.Client, token string) webClient {
	t.Helper()
	server, err := web.Listen(t.Context(), "127.0.0.1:0", token, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close(); _ = server.Wait() })
	hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	t.Cleanup(hc.CloseIdleConnections)
	return webClient{server: server, http: hc, token: token}
}

func browserCall[T any](t *testing.T, b webClient, method, path string, body *wire.StartRequest, status int) T {
	t.Helper()
	var out T
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, b.server.URL()+path, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", b.server.URL())
	req.Header.Set("Authorization", "Bearer "+b.token)
	if body != nil {
		req.Header.Set("Content-Type", wire.ContentJSON)
	}
	resp, err := b.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != status {
		t.Fatalf("%s %s: status = %d, want %d", method, path, resp.StatusCode, status)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}
