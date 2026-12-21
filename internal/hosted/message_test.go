//go:build darwin || linux

package hosted_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/message"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const slackSecret = "fixture-not-a-slack-credential"

func slackOptions(t *testing.T, workspace, conversation string) message.SlackOptions {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "slack-receipts")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return message.SlackOptions{
		SigningSecret: slackSecret, AppID: "A01", TeamID: "T01", UserID: "U01", ChannelID: "D01",
		Workspace: workspace, ConversationID: conversation, ReceiptDir: dir,
	}
}

func slackAdapter(t *testing.T, c *client.Client, opts message.SlackOptions) *message.Slack {
	t.Helper()
	s, err := message.NewSlack(c, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func slackForm(trigger, text string) url.Values {
	return url.Values{"api_app_id": {"A01"}, "team_id": {"T01"}, "channel_id": {"D01"}, "user_id": {"U01"},
		"command": {"/callosum"}, "trigger_id": {trigger}, "text": {text}, "response_url": {"https://example.invalid/sensitive"}}
}

func slackRequest(t *testing.T, form url.Values, when time.Time) *http.Request {
	t.Helper()
	body := form.Encode()
	ts := strconv.FormatInt(when.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(slackSecret))
	_, _ = mac.Write([]byte("v0:" + ts + ":" + body))
	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, message.SlackPath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Slack-Request-Timestamp", ts)
	r.Header.Set("X-Slack-Signature", "v0="+hex.EncodeToString(mac.Sum(nil)))
	return r
}

func slackReply(t *testing.T, s *message.Slack, trigger, text string) string {
	t.Helper()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, slackRequest(t, slackForm(trigger, text), time.Now()))
	return slackResponse(t, w)
}

func slackResponse(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var response struct {
		ResponseType string `json:"response_type"`
		Blocks       []struct {
			Text struct{ Type, Text string } `json:"text"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK || response.ResponseType != "ephemeral" || len(response.Blocks) != 1 || response.Blocks[0].Text.Type != "plain_text" {
		t.Fatalf("Slack reply = %d %q, want an ephemeral plain-text response", w.Code, w.Body)
	}
	return response.Blocks[0].Text.Text
}

func TestSlackObservesAndContinuesAnotherClientsHostedConversation(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		s.answer([]string{"original answer", "continuation answer"}[n])
	})
	rh := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	other, _ := rh.pair("other-client")
	messaging, enrollment := rh.pair("slack-client")
	first := start(ctx, t, other, "seed", "first turn")
	collectAll(ctx, t, other, first.RunID, client.Latest())
	a := slackAdapter(t, messaging, slackOptions(t, e.workspace, first.ConversationID))
	if reply := slackReply(t, a, "101.102.fixture", "status "+first.RunID); !strings.Contains(reply, "original answer") || !strings.Contains(reply, first.RunID) {
		t.Fatalf("status = %q", reply)
	}
	if reply := slackReply(t, a, "102.103.fixture", "status"); !strings.Contains(reply, "original answer") || !strings.Contains(reply, first.RunID) {
		t.Fatalf("latest status = %q", reply)
	}
	reply := slackReply(t, a, "103.104.fixture", "continue "+first.RunID+" another turn")
	id, ok := strings.CutPrefix(reply, "Started run ")
	if !ok || id == first.RunID {
		t.Fatalf("continuation = %q", reply)
	}
	view, err := other.Follow(ctx, id, client.Latest(), func(wire.Frame) error { return nil })
	if err != nil || view.ConversationID != first.ConversationID || view.Text != "continuation answer" {
		t.Fatalf("second client could not follow the same conversation: %+v, %v", view, err)
	}
	if reply := slackReply(t, a, "104.105.fixture", "continue "+first.RunID+" stale prompt"); !strings.Contains(reply, "stale or busy") {
		t.Errorf("stale continuation = %q", reply)
	}
	if err := rh.registry.Revoke(enrollment.Name); err != nil {
		t.Fatal(err)
	}
	if reply := slackReply(t, a, "105.106.fixture", "status "+id); reply != "Hosted access refused." {
		t.Errorf("revoked Slack client = %q", reply)
	}
	if _, err := other.Snapshot(ctx, id); err != nil {
		t.Errorf("independent client access: %v", err)
	}
	e.wantModelRequests(2)
}

func TestSlackRejectsUnsignedAndUnboundCommands(t *testing.T) {
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.answer("answer") })
	rh := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	c, _ := rh.pair("slack-client")
	first := start(testCtx(t), t, c, "seed", "first turn")
	collectAll(testCtx(t), t, c, first.RunID, client.Latest())
	a := slackAdapter(t, c, slackOptions(t, e.workspace, first.ConversationID))
	for _, tc := range []struct {
		name, field string
		want        int
	}{
		{"wrong app", "api_app_id", http.StatusForbidden}, {"wrong team", "team_id", http.StatusForbidden},
		{"wrong sender", "user_id", http.StatusForbidden}, {"wrong channel", "channel_id", http.StatusForbidden},
		{"wrong command", "command", http.StatusForbidden}, {"missing delivery ID", "trigger_id", http.StatusForbidden},
		{"tampered", "", http.StatusUnauthorized}, {"expired", "", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := slackForm("101.102.fixture", "continue "+first.RunID+" do not submit")
			when := time.Now()
			if tc.field != "" {
				form.Set(tc.field, "")
			}
			if tc.name == "expired" {
				when = when.Add(-10 * time.Minute)
			}
			r := slackRequest(t, form, when)
			if tc.name == "tampered" {
				r.Header.Set("X-Slack-Signature", "v0="+strings.Repeat("a", 64))
			}
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != tc.want || w.Body.Len() != 0 {
				t.Errorf("response: %d %q, want %d and empty body", w.Code, w.Body, tc.want)
			}
		})
	}
	e.wantModelRequests(1)
}

func TestSlackNeverResendsAfterUncertainDispatch(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.answer("answer") })
	arrived, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var attempts atomic.Int32
	rh := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{Barrier: func(name string) {
		if name == "before-input" && attempts.Add(1) == 2 {
			close(arrived)
			<-release
		}
	}})}, hosted.RemoteOptions{})
	t.Cleanup(unblock)
	other, _ := rh.pair("other-client")
	c, _ := rh.pair("slack-client")
	first := start(ctx, t, other, "seed", "first turn")
	collectAll(ctx, t, other, first.RunID, client.Latest())
	opts := slackOptions(t, e.workspace, first.ConversationID)
	a := slackAdapter(t, c, opts)
	const delivery = "107.108.fixture"
	text := "continue " + first.RunID + " fixture prompt not in receipts"
	requestCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req := slackRequest(t, slackForm(delivery, text), time.Now()).WithContext(requestCtx)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { defer close(done); a.ServeHTTP(w, req) }()
	select {
	case <-arrived:
	case <-ctx.Done():
		t.Fatal("host never reached admission")
	}
	const duplicate = "Delivery already handled; not submitted again. Check the hosted conversation."
	if got := slackReply(t, a, delivery, text); got != duplicate {
		t.Errorf("concurrent retry = %q", got)
	}
	cancel() // the host still owns its accepted request
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("adapter did not return after disconnect")
	}
	if got := slackResponse(t, w); !strings.Contains(got, "Continuation not confirmed") {
		t.Errorf("uncertain reply = %q", got)
	}
	// Reopen the same delivery directory, using the same paired client.
	b := slackAdapter(t, c, opts)
	if got := slackReply(t, b, delivery, text); got != duplicate {
		t.Errorf("retry on fresh adapter = %q", got)
	}
	unblock()
	// Verify the host finishes the one continuation in the original conversation.
	var next string
	for next == "" {
		turns, err := e.runtime(runtime.Seams{}).Turns(ctx, first.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		switch len(turns) {
		case 2:
			next = turns[1].RunID
		case 1:

			select {
			case <-ctx.Done():
				t.Fatal("continuation did not appear in hosted history")
			case <-time.After(5 * time.Millisecond):
			}
		default:
			t.Fatalf("got %d turns, want 1 or 2", len(turns))
		}
	}
	view, err := other.Follow(ctx, next, client.Latest(), func(wire.Frame) error { return nil })
	if err != nil || view.Status != wire.StatusEnded {
		t.Fatalf("continuation did not finish: %+v, %v", view, err)
	}
	entries, err := os.ReadDir(opts.ReceiptDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("want one receipt after repeated delivery: %v, %v", entries, err)
	}
	entry, err := entries[0].Info()
	if err != nil || entry.Size() != 0 || !strings.HasPrefix(entry.Name(), "slack-") || strings.Contains(entry.Name(), delivery) {
		t.Errorf("want an opaque receipt with no payload: %v, %v", entry, err)
	}
	e.wantModelRequests(2)
}
