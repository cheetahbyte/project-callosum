//go:build darwin || linux

package web_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

const samples = "../../apps/web/src/live/samples"

var update = flag.Bool("update", false, "rewrite the sample responses the web interface is checked against")

var (
	conversationID = strings.Repeat("a", 32)
	firstRun       = strings.Repeat("b", 32)
	liveRun        = strings.Repeat("c", 32)
)

func tempSocket(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "web-sock-") //nolint:usetesting // A Unix socket path on macOS is limited to 103 bytes.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "h.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	host := &http.Server{ReadHeaderTimeout: time.Second, ErrorLog: log.New(io.Discard, "", 0), Handler: handler}
	t.Cleanup(func() { _ = host.Close() })
	go func() { _ = host.Serve(ln) }()
	return path
}

func serveHost(t *testing.T, handler http.HandlerFunc) *web.Server {
	t.Helper()
	c := client.New(tempSocket(t, handler))
	t.Cleanup(c.CloseIdleConnections)
	srv, err := web.Listen(t.Context(), web.Options{Address: "127.0.0.1:0", Source: c})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close(); _ = srv.Wait() })
	return srv
}

func open(ctx context.Context, t *testing.T, srv *web.Server, path string) (int, io.Reader) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL()+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp.StatusCode, resp.Body
}

func reply(t *testing.T, w http.ResponseWriter, body any) {
	t.Helper()
	w.Header().Set("Content-Type", wire.ContentJSON)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		t.Error(err)
	}
}

func sampleThreads() runtime.ProjectThreadsView {
	at := time.Date(2027, 1, 1, 9, 30, 0, 0, time.UTC)
	return runtime.ProjectThreadsView{Version: 1, Threads: []runtime.ProjectThreadItem{
		{Project: "callosum", ProjectID: "dir-callosum", ProjectPath: "/work/callosum", ThreadItem: runtime.ThreadItem{
			ID: conversationID, Workspace: "/work/callosum", Title: "Retry slow uploads", State: "unfinished", Updated: at,
			Progress: runtime.RunProgress{Tool: "shell", LastActivity: at},
		}},
		{Project: "homelab", ProjectID: "dir-homelab", ProjectPath: "/work/homelab", ThreadItem: runtime.ThreadItem{
			ID: strings.Repeat("d", 32), Workspace: "/work/homelab", Title: "Nightly backups", State: "failed", Updated: at.Add(-time.Hour),
		}},
	}}
}

func sampleThread() runtime.ConversationView {
	at, elapsed := time.Date(2027, 1, 1, 9, 30, 0, 0, time.UTC), int64(72_000)
	return runtime.ConversationView{Version: 1, ID: conversationID, Turns: []runtime.TurnItem{
		{
			RunID: firstRun, StartedAt: at, Prompt: "Make uploads retry.", Outcome: "completed",
			Attachments:    []runtime.AttachmentItem{{Name: "log.txt", MIME: "text/plain", Size: 12, Path: "/private/log.txt"}},
			Steering:       []runtime.SteeringItem{{State: "delivered", Content: "Only for timeouts."}},
			Answer:         "Ich prüfe das.Fertig.",
			CommentaryEnds: []int{len("Ich prüfe das.")}, ElapsedMS: &elapsed,
			ActivitySummary: []runtime.ActivityItem{{Tool: "shell", Count: 3, Failed: 1}, {Tool: "read", Count: 2}},
			ChangedPaths:    []string{"internal/upload.go"},
		},
		{RunID: liveRun, StartedAt: at.Add(time.Minute), Prompt: "Now the changelog.", Steering: []runtime.SteeringItem{}, Outcome: "unfinished"},
	}}
}

func sampleFrames() []wire.Frame {
	return []wire.Frame{
		{Cursor: 4, Snapshot: &wire.Snapshot{RunID: liveRun, ConversationID: conversationID, Cursor: 4, Status: wire.StatusActive, State: "streaming", Text: "I added"}},
		{Cursor: 5, Event: &wire.Event{Kind: wire.EventText, Text: " an entry."}},
		{Cursor: 6, Event: &wire.Event{Kind: wire.EventOutcome, Result: &wire.Result{Outcome: "completed"}}},
	}
}

func sampleAssistants() runtime.AssistantsView {
	chat := sampleThreads().Threads[0].ThreadItem
	work := runtime.ProjectWorkItem{ProjectID: "garden", ProjectName: "Garden", Workspace: "/work/garden", ConversationID: strings.Repeat("d", 32), RunID: firstRun, Outcome: "running"}
	return runtime.AssistantsView{Version: runtime.ReadVersion, Assistants: []runtime.AssistantItem{{ID: strings.Repeat("e", 32), Name: "Ada", Avatar: runtime.AvatarItem{Color: "#123456"}, Chat: &chat, Work: []runtime.ProjectWorkItem{work}}}}
}

func TestReadRoutesMatchTheSamples(t *testing.T) {
	srv := serveHost(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
			t.Error("adapter changed something or sent a credential")
		}
		switch r.URL.Path {
		case "/v1/assistants":
			reply(t, w, sampleAssistants())
		case "/v1/assistants/" + strings.Repeat("e", 32) + "/chat":
			reply(t, w, sampleThread())
		case "/v1/threads":
			reply(t, w, sampleThreads())
		case "/v1/threads/" + conversationID:
			reply(t, w, sampleThread())
		case "/v1/runs/" + liveRun + "/events":
			for _, f := range sampleFrames() {
				reply(t, w, f)
			}
		default:
			http.NotFound(w, r)
		}
	})
	for name, path := range map[string]string{
		"assistants.json":     "/api/assistants",
		"assistant-chat.json": "/api/assistants/" + strings.Repeat("e", 32) + "/chat",
		"threads.json":        "/api/threads",
		"thread.json":         "/api/threads/" + conversationID,
		"events.ndjson":       "/api/runs/" + liveRun + "/events",
	} {
		t.Run(name, func(t *testing.T) {
			status, body := open(t.Context(), t, srv, path)
			got, err := io.ReadAll(body)
			if err != nil || status != http.StatusOK {
				t.Fatalf("status = %d, err = %v", status, err)
			}
			if bytes.Contains(got, []byte("/private/")) {
				t.Error("response names a local attachment path")
			}
			if *update {
				if err = os.WriteFile(filepath.Join(samples, name), got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := fs.ReadFile(os.DirFS(samples), name)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("response differs from the sample %s; run this test with -update and check the web interface", name)
			}
		})
	}
}

func TestStreamReportsAnotherOwner(t *testing.T) {
	srv := serveHost(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		reply(t, w, wire.ErrorResponse{Error: wire.Error{Code: wire.CodeNotOwner, Message: "elsewhere"}})
	})
	status, body := open(t.Context(), t, srv, "/api/runs/"+firstRun+"/events")
	var refused wire.ErrorResponse
	if err := json.NewDecoder(body).Decode(&refused); err != nil || status != http.StatusConflict || refused.Error.Code != wire.CodeNotOwner {
		t.Fatalf("other owner = %d %+v, err = %v", status, refused, err)
	}
}

func TestStreamOutlivesServerTimeoutsAndEndsWithTheClient(t *testing.T) {
	if testing.Short() {
		t.Skip("waits past the server's read and write timeouts")
	}
	t.Parallel()
	left := make(chan struct{})
	srv := serveHost(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("leaving the stream sent a command")
		}
		frames := sampleFrames()
		reply(t, w, frames[0])
		_ = http.NewResponseController(w).Flush()
		select {
		case <-time.After(21 * time.Second):
		case <-r.Context().Done():
			t.Error("stream was cut while idle")
			return
		}
		reply(t, w, frames[1])
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
		close(left)
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, body := open(ctx, t, srv, "/api/runs/"+liveRun+"/events")
	lines := bufio.NewScanner(body)
	for want := range 2 {
		if !lines.Scan() {
			t.Fatalf("stream ended before frame %d: %v", want, lines.Err())
		}
	}
	cancel()
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Fatal("the host still serves a client that left")
	}
}
