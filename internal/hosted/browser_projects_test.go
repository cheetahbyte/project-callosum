//go:build darwin || linux

package hosted_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

type checkout struct {
	env  *durableEnv
	host *testHost
	c    *client.Client
}

func checkouts(t *testing.T, e *durableEnv, n int) []checkout {
	t.Helper()
	e.dataDir = filepath.Join(shortDir(t), "data")
	var all []checkout
	for range n {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		path, err := client.SocketPath(e.dataDir, dir)
		if err != nil {
			t.Fatal(err)
		}
		own := *e
		own.workspace, own.path = dir, path
		c := client.New(path)
		t.Cleanup(c.CloseIdleConnections)
		all = append(all, checkout{env: &own, c: c, host: serveHost(t, path, hosted.Options{Runtime: own.runtime(runtime.Seams{}), DataDir: e.dataDir})})
	}
	return all
}

func browserStream(t *testing.T, b webClient, runID string) (*json.Decoder, int) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, b.server.URL()+"/api/runs/"+runID+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	resp, err := b.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return json.NewDecoder(resp.Body), resp.StatusCode
}

func TestBrowserReachesEveryProject(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		if s.wait(gate) {
			s.answer("Answer.")
		}
	})
	all := checkouts(t, e, 2)
	b := browser(t, web.Local(e.dataDir), strings.Repeat("ba", 32))

	var runs []wire.Snapshot
	for i, at := range all {
		run := start(ctx, t, at.c, "first-"+string(rune('a'+i)), "work here")
		runs = append(runs, run)
		frames, status := browserStream(t, b, run.RunID)
		var first wire.Frame
		if err := frames.Decode(&first); err != nil || status != http.StatusOK || first.Snapshot == nil || first.Snapshot.Status != wire.StatusActive {
			t.Fatalf("live reply = %d %+v, %v", status, first, err)
		}
		release(ctx, t, gate)
		var last wire.Frame
		for frames.More() {
			last = wire.Frame{}
			if err := frames.Decode(&last); err != nil {
				t.Fatal(err)
			}
		}
		if last.Event == nil || last.Event.Kind != wire.EventOutcome {
			t.Fatalf("last frame = %+v", last)
		}
	}

	list := browserCall[runtime.ProjectThreadsView](t, b, http.MethodGet, "/api/threads", nil, http.StatusOK)
	if len(list.Threads) != 2 || list.Threads[0].ProjectID == "" || list.Threads[0].ProjectID == list.Threads[1].ProjectID {
		t.Fatalf("list = %+v", list.Threads)
	}

	if err := all[0].host.stop(); err != nil {
		t.Fatal(err)
	}
	next := wire.StartRequest{RequestID: "second", ConversationID: runs[0].ConversationID, ExpectedRunID: runs[0].RunID, Prompt: "go on"}
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/continue", &next, http.StatusServiceUnavailable)
	next.ConversationID, next.ExpectedRunID = runs[1].ConversationID, runs[1].RunID
	sent := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/continue", &next, http.StatusCreated)
	release(ctx, t, gate)
	collectAll(ctx, t, all[1].c, sent.Run.RunID, client.Latest())

	if err := all[1].host.stop(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(all[1].env.workspace); err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		view := browserCall[runtime.ConversationView](t, b, http.MethodGet, "/api/threads/"+run.ConversationID, nil, http.StatusOK)
		if len(view.Turns) == 0 || view.Turns[0].Answer != "Answer." {
			t.Errorf("saved conversation = %+v", view)
		}
		frames, status := browserStream(t, b, run.RunID)
		var only wire.Frame
		if err := frames.Decode(&only); err != nil || status != http.StatusOK || only.Snapshot == nil || !only.Snapshot.Saved || only.Snapshot.Text != "Answer." {
			t.Errorf("saved run = %d %+v, %v", status, only, err)
		}
	}
	if list = browserCall[runtime.ProjectThreadsView](t, b, http.MethodGet, "/api/threads", nil, http.StatusOK); len(list.Threads) != 2 {
		t.Errorf("list without hosts = %+v", list.Threads)
	}
	if hosts := client.LocalHosts(ctx, e.dataDir); len(hosts) != 0 {
		t.Errorf("reading started %+v", hosts)
	}
	browserCall[wire.ErrorResponse](t, b, http.MethodGet, "/api/threads/"+strings.Repeat("0", 32), nil, http.StatusNotFound)
	e.wantModelRequests(3)
}

func TestBrowserNamesWorkOutsideAHost(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		if s.wait(gate) {
			s.answer("Answer.")
		}
	})
	all := checkouts(t, e, 2)
	if err := all[0].host.stop(); err != nil {
		t.Fatal(err)
	}
	b := browser(t, web.Local(e.dataDir), strings.Repeat("ba", 32))
	accepted, done := make(chan string, 1), make(chan error, 1)
	go func() {
		_, err := all[0].env.runtime(runtime.Seams{}).Run(ctx, runtime.Request{Prompt: "standalone", RequestID: "cli"}, func(ev runtime.Event) {
			if ev.Accepted != nil {
				accepted <- ev.Accepted.RunID
			}
		})
		done <- err
	}()
	id := receive(ctx, t, accepted)
	frames, status := browserStream(t, b, id)
	var refused wire.ErrorResponse
	if err := frames.Decode(&refused); err != nil || status != http.StatusConflict || refused.Error.Code != wire.CodeNotOwner {
		t.Errorf("standalone run = %d %+v, %v", status, refused, err)
	}
	release(ctx, t, gate)
	if err := receive(ctx, t, done); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserFollowsAWorktreeThroughItsHost(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		if s.wait(gate) {
			s.answer("Answer.")
		}
	})
	all := checkouts(t, e, 2)
	source := all[1]
	codingRepo(t, source.env.workspace)
	if _, err := source.env.runtime(runtime.Seams{}).CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	resp, err := source.c.Start(ctx, wire.StartRequest{RequestID: "placed", Prompt: "work apart", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	b := browser(t, web.Local(e.dataDir), strings.Repeat("ba", 32))
	frames, status := browserStream(t, b, resp.Run.RunID)
	var first wire.Frame
	if err = frames.Decode(&first); err != nil || status != http.StatusOK || first.Snapshot == nil || first.Snapshot.Status != wire.StatusActive {
		t.Errorf("worktree reply = %d %+v, %v", status, first, err)
	}
	release(ctx, t, gate)
	collectAll(ctx, t, source.c, resp.Run.RunID, client.Latest())
}
