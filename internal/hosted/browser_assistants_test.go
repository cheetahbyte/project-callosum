//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/project-callosum/internal/web"
	"github.com/cheetahbyte/soma/pkg/soma"
	somawire "github.com/cheetahbyte/soma/pkg/wire"
)

func TestBrowserOpensAndContinuesDesktopAssistantChat(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.answer("Saved reply.") })
	at := checkouts(t, e, 1)[0]
	rt := at.env.runtime(runtime.Seams{})
	a, err := rt.CreateAssistant(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	b := browser(t, web.Local(e.dataDir, nil))
	list := browserCall[runtime.AssistantsView](t, b, http.MethodGet, "/api/assistants", nil, http.StatusOK)
	if len(list.Assistants) != 1 || list.Assistants[0].ID != a.ID || list.Assistants[0].Chat != nil {
		t.Fatalf("new assistant = %+v", list)
	}
	path := "/api/assistants/" + a.ID + "/chat"
	empty := browserCall[runtime.ConversationView](t, b, http.MethodGet, path, nil, http.StatusOK)
	if empty.ID != "" || len(empty.Turns) != 0 {
		t.Fatalf("new chat = %+v", empty)
	}
	e.wantModelRequests(0)
	first, err := at.c.LocalChat(ctx, wire.LocalChatRequest{AssistantID: a.ID, RequestID: "desktop", Prompt: "begin"})
	if err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, at.c, first.Run.RunID, client.Latest())
	saved := browserCall[runtime.ConversationView](t, b, http.MethodGet, path, nil, http.StatusOK)
	if saved.ID != first.Run.ConversationID || len(saved.Turns) != 1 || saved.Turns[0].Answer != "Saved reply." {
		t.Fatalf("desktop chat = %+v", saved)
	}
	next := map[string]string{"request_id": "browser", "prompt": "go on"}
	second := browserCall[wire.StartResponse](t, b, http.MethodPost, path, next, http.StatusCreated)
	if second.Run.ConversationID != saved.ID {
		t.Fatalf("continued another chat: %+v", second)
	}
	collectAll(ctx, t, at.c, second.Run.RunID, client.Latest())
	again := browserCall[wire.StartResponse](t, b, http.MethodPost, path, next, http.StatusOK)
	if !again.Duplicate || again.Run.RunID != second.Run.RunID {
		t.Fatalf("receipt = %+v", again)
	}
	reloaded := browser(t, web.Local(e.dataDir, nil))
	transcript := browserCall[runtime.ConversationView](t, reloaded, http.MethodGet, path, nil, http.StatusOK)
	if transcript.ID != saved.ID || len(transcript.Turns) != 2 {
		t.Fatalf("reloaded chat = %+v", transcript)
	}
	threads := browserCall[runtime.ProjectThreadsView](t, b, http.MethodGet, "/api/threads", nil, http.StatusOK)
	for _, thread := range threads.Threads {
		if thread.ID == saved.ID {
			t.Fatal("main chat appears as project work")
		}
	}
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/assistants/manage", map[string]string{"action": "create"}, http.StatusNotFound)
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/assistants/"+strings.Repeat("f", 32)+"/chat", next, http.StatusNotFound)
	browserCall[wire.ErrorResponse](t, b, http.MethodGet, "/api/assistants/short/chat", nil, http.StatusBadRequest)
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, path, map[string]string{"request_id": "bad", "prompt": "message", "workspace": "/tmp"}, http.StatusBadRequest)
	e.wantModelRequests(2)
}

func TestBrowserStartsAssistantHostOnlyToSendAndRecoversLaunchFailure(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.answer("Ready.") })
	at := checkouts(t, e, 1)[0]
	rt := at.env.runtime(runtime.Seams{})
	a, err := rt.CreateAssistant(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	launched, broken := 0, true
	var owned *client.Client
	b := browser(t, web.Local(e.dataDir, func(_ context.Context, workspace string) error {
		launched++
		if workspace != e.dataDir {
			t.Errorf("assistant host = %q, want data directory", workspace)
		}
		if broken {
			return errors.New("test launch failed")
		}
		own := *e
		own.workspace = workspace
		own.path, err = client.SocketPath(e.dataDir, workspace)
		if err != nil {
			return err
		}
		serveHost(t, own.path, hosted.Options{Runtime: own.runtime(runtime.Seams{}), DataDir: e.dataDir})
		owned = client.New(own.path)
		t.Cleanup(owned.CloseIdleConnections)
		return nil
	}))
	path := "/api/assistants/" + a.ID + "/chat"
	browserCall[runtime.ConversationView](t, b, http.MethodGet, path, nil, http.StatusOK)
	if launched != 0 {
		t.Fatal("reading launched a host")
	}
	body := map[string]string{"request_id": "first", "prompt": "hello"}
	refused := browserCall[wire.ErrorResponse](t, b, http.MethodPost, path, body, http.StatusServiceUnavailable)
	if refused.Error.Code != "host_not_started" {
		t.Fatalf("launch failure = %+v", refused)
	}
	e.wantModelRequests(0)
	broken = false
	sent := browserCall[wire.StartResponse](t, b, http.MethodPost, path, body, http.StatusCreated)
	collectAll(ctx, t, owned, sent.Run.RunID, client.Latest())
	if launched != 2 {
		t.Fatalf("launches = %d", launched)
	}
	e.wantModelRequests(1)
}

func TestBrowserAssistantQuestionsAcrossReconnect(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("ask", "ask_user", askWhichDay)
			return
		}
		s.answer("Answered.")
	})
	at := checkouts(t, e, 1)[0]
	a, err := at.env.runtime(runtime.Seams{}).CreateAssistant(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	b := browser(t, web.Local(e.dataDir, nil))
	first, err := at.c.LocalChat(ctx, wire.LocalChatRequest{AssistantID: a.ID, RequestID: "desktop", Prompt: "plan", Questions: true})
	if err != nil {
		t.Fatal(err)
	}
	var questions []runtime.UserQuestion
	for len(questions) == 0 {
		if ctx.Err() != nil {
			t.Fatal("no assistant question")
		}
		time.Sleep(10 * time.Millisecond)
		questions = browserCall[runtime.UserQuestionsView](t, b, http.MethodGet, "/api/questions", nil, http.StatusOK).Questions
	}
	list := browserCall[runtime.AssistantsView](t, b, http.MethodGet, "/api/assistants", nil, http.StatusOK)
	if list.Assistants[0].Chat == nil || list.Assistants[0].Chat.ID != questions[0].ConversationID || list.Assistants[0].Chat.State != "unfinished" {
		t.Fatalf("live chat = %+v", list)
	}
	frames, status := browserStream(t, b, first.Run.RunID)
	var frame wire.Frame
	if err = frames.Decode(&frame); err != nil || status != http.StatusOK || frame.Snapshot == nil || frame.Snapshot.Status != wire.StatusActive {
		t.Fatalf("live assistant = %+v, status %d, %v", frame, status, err)
	}
	reopened := browser(t, web.Local(e.dataDir, nil))
	browserCall[struct{}](t, reopened, http.MethodPost, "/api/questions/"+questions[0].ID+"/answer", runtime.UserAnswer{Custom: "Tuesday"}, http.StatusOK)
	collectAll(ctx, t, at.c, first.Run.RunID, client.Latest())
	for frame.Snapshot == nil || frame.Snapshot.Status != wire.StatusEnded {
		if frame.Event != nil && frame.Event.Kind == wire.EventOutcome {
			break
		}
		if err = frames.Decode(&frame); err != nil {
			t.Fatal(err)
		}
	}
	transcript := browserCall[runtime.ConversationView](t, reopened, http.MethodGet, "/api/assistants/"+a.ID+"/chat", nil, http.StatusOK)
	if len(transcript.Turns) != 1 || transcript.Turns[0].Answer != "Answered." {
		t.Fatalf("answered transcript = %+v", transcript)
	}
	browserCall[wire.ErrorResponse](t, b, http.MethodPost, "/api/questions/"+questions[0].ID+"/answer", runtime.UserAnswer{Custom: "Monday"}, http.StatusConflict)
}

func TestBrowserSteersAndCancelsDesktopAssistant(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.wait(gate) })
	at := checkouts(t, e, 1)[0]
	a, err := at.env.runtime(runtime.Seams{}).CreateAssistant(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	first, err := at.c.LocalChat(ctx, wire.LocalChatRequest{AssistantID: a.ID, RequestID: "desktop", Prompt: "work"})
	if err != nil {
		t.Fatal(err)
	}
	b := browser(t, web.Local(e.dataDir, nil))
	path := "/api/runs/" + first.Run.RunID
	body := map[string]string{"request_id": "steer", "message": "Be brief"}
	steer := browserCall[wire.SteerResponse](t, b, http.MethodPost, path+"/steer", body, http.StatusOK)
	again := browserCall[wire.SteerResponse](t, b, http.MethodPost, path+"/steer", body, http.StatusOK)
	if steer.SteeringID == "" || again.SteeringID != steer.SteeringID || !again.Duplicate {
		t.Fatalf("steer = %+v, replay = %+v", steer, again)
	}
	browserCall[wire.Snapshot](t, b, http.MethodPost, path+"/cancel", struct{}{}, http.StatusOK)
	collectAll(ctx, t, at.c, first.Run.RunID, client.Latest())
	view := browserCall[runtime.ConversationView](t, b, http.MethodGet, "/api/assistants/"+a.ID+"/chat", nil, http.StatusOK)
	if len(view.Turns) != 1 || view.Turns[0].Outcome != "cancelled" || len(view.Turns[0].Steering) != 1 {
		t.Fatalf("cancelled main chat = %+v", view)
	}
}

func TestBrowserAssistantProjectWorkReportsWithoutAnotherMessage(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("work", "start_work", `{"project":"garden","instructions":"check garden"}`)
		case 1:
			s.answer("Started.")
		case 2:
			s.toolCall("ask", "ask_user", askWhichDay)
		case 3:
			s.answer("Still working.")
		case 4:
			if s.wait(gate) {
				s.answer("Garden checked.")
			}
		default:
			s.answer("Garden report.")
		}
	})
	at := checkouts(t, e, 1)[0]
	rt := at.env.runtime(runtime.Seams{})
	p, err := rt.CreateProject(ctx, "garden")
	if err != nil {
		t.Fatal(err)
	}
	a := addHostedAgent(ctx, t, rt, p.ID, "ada")
	first, err := at.c.LocalChat(ctx, wire.LocalChatRequest{AssistantID: a.ID, RequestID: "desktop", Prompt: "check garden", Questions: true})
	if err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, at.c, first.Run.RunID, client.Latest())
	b := browser(t, web.Local(e.dataDir, nil))
	var questions []runtime.UserQuestion
	for len(questions) == 0 {
		if ctx.Err() != nil {
			t.Fatal("no project question")
		}
		time.Sleep(10 * time.Millisecond)
		questions = browserCall[runtime.UserQuestionsView](t, b, http.MethodGet, "/api/questions", nil, http.StatusOK).Questions
	}
	list := browserCall[runtime.AssistantsView](t, b, http.MethodGet, "/api/assistants", nil, http.StatusOK)
	item := list.Assistants[0]
	if item.Chat == nil || item.Chat.State != "completed" || len(item.Work) != 1 || item.Work[0].Outcome != "running" || questions[0].ConversationID != item.Chat.ID || questions[0].CodingConversationID != item.Work[0].ConversationID {
		t.Fatalf("linked activity = %+v, questions = %+v", item, questions)
	}
	chatPath := "/api/assistants/" + a.ID + "/chat"
	linked := browserCall[runtime.ConversationView](t, b, http.MethodGet, chatPath, nil, http.StatusOK)
	if len(linked.Turns[0].ProjectWork) != 1 {
		t.Fatal("missing project work link")
	}
	message := browserCall[wire.StartResponse](t, b, http.MethodPost, chatPath, map[string]string{"request_id": "while-working", "prompt": "Can we still chat?"}, http.StatusCreated)
	collectAll(ctx, t, at.c, message.Run.RunID, client.Latest())
	if message.Run.ConversationID != item.Chat.ID {
		t.Fatal("chat during project work changed main conversation")
	}
	browserCall[struct{}](t, b, http.MethodPost, "/api/questions/"+questions[0].ID+"/answer", runtime.UserAnswer{Custom: "Tuesday"}, http.StatusOK)
	release(ctx, t, gate)
	reloaded := browser(t, web.Local(e.dataDir, nil))
	for {
		saved := browserCall[runtime.ConversationView](t, reloaded, http.MethodGet, chatPath, nil, http.StatusOK)
		if len(saved.Turns) == 3 && saved.Turns[2].Outcome == "completed" {
			if !saved.Turns[2].ProjectSessionReply || saved.Turns[1].Answer != "Still working." || saved.Turns[2].Answer != "Garden report." || saved.Turns[0].ProjectWork[0].Outcome != "completed" {
				t.Fatalf("automatic report = %+v", saved)
			}
			break
		}
		if ctx.Err() != nil {
			t.Fatal("no proactive report")
		}
		time.Sleep(10 * time.Millisecond)
	}
	work := browserCall[runtime.ConversationView](t, b, http.MethodGet, "/api/threads/"+item.Work[0].ConversationID, nil, http.StatusOK)
	if len(work.Turns) != 1 || work.Turns[0].Answer != "Garden checked." {
		t.Fatalf("project work = %+v", work)
	}
	e.wantModelRequests(6)
}

func TestBrowserAssistantFailureThenRecovery(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.done("", soma.StopEnd, &somawire.Error{Kind: "other", Message: "fixture failure"})
			return
		}
		s.answer("Recovered.")
	})
	at := checkouts(t, e, 1)[0]
	a, err := at.env.runtime(runtime.Seams{}).CreateAssistant(ctx, "ada")
	if err != nil {
		t.Fatal(err)
	}
	b := browser(t, web.Local(e.dataDir, nil))
	first, err := at.c.LocalChat(ctx, wire.LocalChatRequest{AssistantID: a.ID, RequestID: "first", Prompt: "try"})
	if err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, at.c, first.Run.RunID, client.Latest())
	path := "/api/assistants/" + a.ID + "/chat"
	failed := browserCall[runtime.ConversationView](t, b, http.MethodGet, path, nil, http.StatusOK)
	if len(failed.Turns) != 1 || failed.Turns[0].Outcome != "failed" || failed.Turns[0].Failure == "" {
		t.Fatalf("failure = %+v", failed)
	}
	next := browserCall[wire.StartResponse](t, b, http.MethodPost, path, map[string]string{"request_id": "second", "prompt": "try again"}, http.StatusCreated)
	collectAll(ctx, t, at.c, next.Run.RunID, client.Latest())
	recovered := browserCall[runtime.ConversationView](t, b, http.MethodGet, path, nil, http.StatusOK)
	if recovered.ID != failed.ID || len(recovered.Turns) != 2 || recovered.Turns[1].Answer != "Recovered." {
		t.Fatalf("recovery = %+v", recovered)
	}
	e.wantModelRequests(2)
}
