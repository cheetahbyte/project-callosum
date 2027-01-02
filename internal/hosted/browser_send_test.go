//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/web"
)

func TestBrowserStartsTheProjectToSend(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Answer.")
	})
	at := checkouts(t, e, 1)[0]
	first := start(ctx, t, at.c, "first", "begin")
	collectAll(ctx, t, at.c, first.RunID, client.Latest())
	if err := at.host.stop(); err != nil {
		t.Fatal(err)
	}
	launched, broken := 0, true
	b := browser(t, web.Local(e.dataDir, func(_ context.Context, workspace string) error {
		launched++
		if workspace != at.env.workspace {
			t.Errorf("launched %q, want %q", workspace, at.env.workspace)
		}
		if broken {
			return errors.New("no provider")
		}
		at.host = serveHost(t, at.env.path, hosted.Options{Runtime: at.env.runtime(runtime.Seams{}), DataDir: e.dataDir})
		return nil
	}))

	next := map[string]string{"request_id": "second", "conversation_id": first.ConversationID, "expected_run_id": first.RunID, "prompt": "go on"}
	failed := browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/continue", next, http.StatusServiceUnavailable)
	if failed.Error.Code != "host_not_started" || !strings.Contains(failed.Error.Message, "no provider") {
		t.Errorf("failed launch = %+v", failed.Error)
	}
	e.wantModelRequests(1)

	broken = false
	sent := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/continue", next, http.StatusCreated)
	collectAll(ctx, t, at.c, sent.Run.RunID, client.Latest())
	again := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/continue", next, http.StatusOK)
	if !again.Duplicate || again.Run.RunID != sent.Run.RunID || sent.Run.ConversationID != first.ConversationID {
		t.Errorf("sent = %+v, again = %+v", sent, again)
	}

	list := browserCall[runtime.ProjectThreadsView](t, b, http.MethodGet, "/api/threads", nil, http.StatusOK)
	fresh := map[string]string{"request_id": "fresh", "project_id": list.Threads[0].ProjectID, "prompt": "something else"}
	started := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/start", fresh, http.StatusCreated)
	if started.Run.ConversationID == first.ConversationID {
		t.Error("a new chat continued the old one")
	}
	collectAll(ctx, t, at.c, started.Run.RunID, client.Latest())
	rt := at.env.runtime(runtime.Seams{})
	for _, id := range []string{sent.Run.RunID, started.Run.RunID} {
		if run, err := rt.ReadRun(ctx, id); err != nil || !run.Run.Retained {
			t.Errorf("browser run %s retained = %+v, %v", id, run.Run.Retained, err)
		}
	}
	fresh["project_id"] = "dir-unknown"
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/start", fresh, http.StatusNotFound)
	e.wantModelRequests(3)
	if launched != 2 {
		t.Errorf("launched %d times, want one failure and one start", launched)
	}

	if err := at.host.stop(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(at.env.workspace); err != nil {
		t.Fatal(err)
	}
	next["request_id"], next["expected_run_id"] = "third", sent.Run.RunID
	gone := browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/continue", next, http.StatusConflict)
	if gone.Error.Code != "checkout_missing" || launched != 2 {
		t.Errorf("missing checkout = %+v after %d launches", gone.Error, launched)
	}
}

func TestBrowserContinuesAWorktreeThroughItsHost(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Answer.")
	})
	at := checkouts(t, e, 1)[0]
	codingRepo(t, at.env.workspace)
	if _, err := at.env.runtime(runtime.Seams{}).CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	placed, err := at.c.Start(ctx, wire.StartRequest{RequestID: "placed", Prompt: "work apart", Worktree: true})
	if err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, at.c, placed.Run.RunID, client.Latest())
	b := browser(t, web.Local(e.dataDir, nil))
	list := browserCall[runtime.ProjectThreadsView](t, b, http.MethodGet, "/api/threads", nil, http.StatusOK)
	if item := list.Threads[0]; item.ProjectPath != at.env.workspace || item.Workspace == at.env.workspace {
		t.Errorf("worktree conversation = %+v", item)
	}
	next := map[string]string{"request_id": "second", "conversation_id": placed.Run.ConversationID, "expected_run_id": placed.Run.RunID, "prompt": "go on"}
	sent := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/continue", next, http.StatusCreated)
	collectAll(ctx, t, at.c, sent.Run.RunID, client.Latest())
	e.wantModelRequests(2)
}

func TestBrowserSteersAndStops(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.wait(gate)
	})
	at := checkouts(t, e, 1)[0]
	run := start(ctx, t, at.c, "first", "begin")
	b := browser(t, web.Local(e.dataDir, nil))
	path := "/api/runs/" + run.RunID
	note := map[string]string{"request_id": "note", "message": "shorter please"}
	steered := browserCall[wire.SteerResponse](t, b, http.MethodPost, path+"/steer", note, http.StatusOK)
	again := browserCall[wire.SteerResponse](t, b, http.MethodPost, path+"/steer", note, http.StatusOK)
	if steered.SteeringID == "" || again.SteeringID != steered.SteeringID || !again.Duplicate {
		t.Errorf("steered = %+v, again = %+v", steered, again)
	}
	browserCall[wire.Snapshot](t, b, http.MethodPost, path+"/cancel", map[string]string{}, http.StatusOK)
	collectAll(ctx, t, at.c, run.RunID, client.Latest())
	view := browserCall[runtime.ConversationView](t, b, http.MethodGet, "/api/threads/"+run.ConversationID, nil, http.StatusOK)
	if len(view.Turns) != 1 || view.Turns[0].Outcome != "cancelled" {
		t.Errorf("stopped conversation = %+v", view.Turns)
	}
	note["request_id"] = "late"
	late := browserCall[wire.ErrorResponse](t, b, http.MethodPost, path+"/steer", note, http.StatusConflict)
	if late.Error.Code != wire.CodeNotSteerable {
		t.Errorf("late steering = %+v", late.Error)
	}
}

func TestBrowserAnswersAQuestion(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 1 {
			s.toolCall("ask", "ask_user", askWhichDay)
			return
		}
		s.answer("Done.")
	})
	at := checkouts(t, e, 1)[0]
	first := start(ctx, t, at.c, "first", "begin")
	collectAll(ctx, t, at.c, first.RunID, client.Latest())
	b := browser(t, web.Local(e.dataDir, nil))
	next := map[string]string{"request_id": "second", "conversation_id": first.ConversationID, "expected_run_id": first.RunID, "prompt": "plan it"}
	sent := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/continue", next, http.StatusCreated)
	var asked []runtime.UserQuestion
	for len(asked) == 0 {
		if ctx.Err() != nil {
			t.Fatal("no question arrived")
		}
		time.Sleep(20 * time.Millisecond)
		asked = browserCall[runtime.UserQuestionsView](t, b, http.MethodGet, "/api/questions", nil, http.StatusOK).Questions
	}
	if asked[0].ConversationID != first.ConversationID || asked[0].RunID != sent.Run.RunID {
		t.Errorf("question = %+v", asked[0])
	}
	path := "/api/questions/" + asked[0].ID + "/answer"
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, path, runtime.UserAnswer{OptionID: "unknown"}, http.StatusBadRequest)
	browserCall[struct{}](t, b, http.MethodPost, path, runtime.UserAnswer{Custom: "Tuesday"}, http.StatusOK)
	late := browserCall[wire.ErrorResponse](t, b, http.MethodPost, path, runtime.UserAnswer{Custom: "Monday"}, http.StatusConflict)
	if late.Error.Code != wire.CodeQuestionUnavailable {
		t.Errorf("second answer = %+v", late.Error)
	}
	collectAll(ctx, t, at.c, sent.Run.RunID, client.Latest())
	e.wantModelRequests(3)
}

func TestBrowserStartsChatsBesideBusyWork(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n > 0 || s.wait(gate) {
			s.answer("Answer.")
		}
	})
	at := checkouts(t, e, 1)[0]
	codingRepo(t, at.env.workspace)
	if _, err := at.env.runtime(runtime.Seams{}).CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	busy := start(ctx, t, at.c, "first", "keep working")
	b := browser(t, web.Local(e.dataDir, nil))
	list := browserCall[runtime.ProjectThreadsView](t, b, http.MethodGet, "/api/threads", nil, http.StatusOK)
	next := map[string]any{"request_id": "here", "project_id": list.Threads[0].ProjectID, "prompt": "something else"}
	beside := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/start", next, http.StatusCreated)
	collectAll(ctx, t, at.c, beside.Run.RunID, client.Latest())
	if beside.Run.Workspace != busy.Workspace {
		t.Errorf("start in the project folder = %q, want %q", beside.Run.Workspace, busy.Workspace)
	}
	next["request_id"], next["worktree"] = "apart", true
	apart := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/start", next, http.StatusCreated)
	collectAll(ctx, t, at.c, apart.Run.RunID, client.Latest())
	again := browserCall[wire.StartResponse](t, b, http.MethodPost, "/api/start", next, http.StatusOK)
	if !again.Duplicate || again.Run.RunID != apart.Run.RunID {
		t.Errorf("repeated start = %+v, want run %s", again, apart.Run.RunID)
	}
	if apart.Run.Workspace == "" || apart.Run.Workspace == at.env.workspace {
		t.Errorf("new worktree = %q", apart.Run.Workspace)
	}
	if still, err := at.c.Snapshot(ctx, busy.RunID); err != nil || still.Status != wire.StatusActive {
		t.Errorf("first run = %+v, %v; want it still working", still, err)
	}
	release(ctx, t, gate)
	collectAll(ctx, t, at.c, busy.RunID, client.Latest())
	e.wantModelRequests(3)
}
