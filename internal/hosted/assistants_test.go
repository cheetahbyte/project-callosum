//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// personalHost serves a durable runtime to paired clients. Serving the same
// environment again restarts it with the same pin and credentials.
type personalHost struct {
	*testHost
	rt   *runtime.Runtime
	base string
}

func (e *durableEnv) servePersonal() *personalHost {
	e.t.Helper()
	rt := e.runtime(runtime.Seams{})
	th := serveHost(e.t, e.path, hosted.Options{Runtime: rt, DataDir: e.dataDir, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	return &personalHost{testHost: th, rt: rt, base: "https://" + th.host.RemoteAddr()}
}

func (e *durableEnv) pairDevice(ctx context.Context, name string) remote.Enrollment {
	e.t.Helper()
	enrollment, err := client.New(e.path).PairClient(ctx, name)
	if err != nil {
		e.t.Fatal(err)
	}
	return enrollment
}

func createHosted(ctx context.Context, t *testing.T, rt *runtime.Runtime, name string) runtime.Assistant {
	t.Helper()
	a, err := rt.CreateAssistant(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func say(ctx context.Context, t *testing.T, c *client.Client, assistant, requestID, message string) wire.Snapshot {
	t.Helper()
	resp, err := c.SendAssistantChat(ctx, assistant, wire.AssistantChatRequest{RequestID: requestID, Prompt: message})
	if err != nil || resp.Duplicate || resp.Run.RunID == "" || resp.Run.ConversationID == "" {
		t.Fatalf("send = %s, %v; want a new turn", dump(resp), err)
	}
	return resp.Run
}

func readChat(ctx context.Context, t *testing.T, c *client.Client, assistant string) runtime.ConversationView {
	t.Helper()
	view, err := c.AssistantChat(ctx, assistant)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func TestHostedAssistantReplySurvivesDisconnectRetryAndRestart(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		if n > 0 {
			t.Errorf("unexpected model request %d", n)
			return
		}
		scripted([]string{"Hello ", "Leo."}, gate)(s)
	})
	h := e.servePersonal()
	ada, bob := createHosted(ctx, t, h.rt, "ada"), createHosted(ctx, t, h.rt, "bob")
	device, other := e.pairDevice(ctx, "mac"), e.pairDevice(ctx, "phone")

	mac := remoteClient(t, h.base, device)
	list, err := mac.Assistants(ctx)
	if err != nil || len(list.Assistants) != 2 || list.Assistants[0].ID != ada.ID || list.Assistants[1].ID != bob.ID {
		t.Fatalf("assistants = %s, %v", dump(list), err)
	}
	if view := readChat(ctx, t, mac, ada.ID); view.ID != "" || view.Turns == nil || len(view.Turns) != 0 {
		t.Fatalf("unused chat = %s", dump(view))
	}

	// The Mac quits after the first words of the reply.
	run := say(ctx, t, mac, ada.ID, "message-1", "Hi")
	watching := observe(ctx, t, mac, run.RunID, client.Latest(), isText("Hello ")).connected(ctx)
	release(ctx, t, gate)
	if _, err = watching.end(ctx); !errors.Is(err, errStop) {
		t.Fatalf("disconnect = %v", err)
	}
	mac.CloseIdleConnections()

	// Reopened, it finds the turn still working and adopts it by resending.
	reopened := remoteClient(t, h.base, device)
	if view := readChat(ctx, t, reopened, ada.ID); view.ID != run.ConversationID || len(view.Turns) != 1 ||
		view.Turns[0].Prompt != "Hi" || view.Turns[0].Outcome != runtime.OutcomeUnfinished {
		t.Fatalf("chat during the reply = %s", dump(view))
	}
	message := wire.AssistantChatRequest{RequestID: "message-1", Prompt: "Hi"}
	again, err := reopened.SendAssistantChat(ctx, ada.ID, message)
	if err != nil || !again.Duplicate || again.Run.RunID != run.RunID || again.Run.Text != "Hello " {
		t.Fatalf("resend = %s, %v; want the working turn", dump(again), err)
	}
	conflicts := func(when string, c *client.Client) {
		t.Helper()
		_, conflict := c.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "message-1", Prompt: "Changed"})
		wantCode(t, when+": changed message", conflict, wire.CodeRequestConflict)
		_, conflict = c.SendAssistantChat(ctx, bob.ID, message)
		wantCode(t, when+": another assistant", conflict, wire.CodeRequestConflict)
	}
	conflicts("while working", reopened)
	// Another device's request IDs are its own, so this is a competing turn.
	_, err = remoteClient(t, h.base, other).SendAssistantChat(ctx, ada.ID, message)
	wantCode(t, "competing turn", err, wire.CodeConversationBusy)

	following := follow(ctx, t, reopened, run.RunID, client.Latest()).connected(ctx)
	release(ctx, t, gate)
	release(ctx, t, gate)
	if _, err = following.end(ctx); err != nil {
		t.Fatal(err)
	}
	wantEnded(t, following.view, run.RunID, "Hello Leo.", "completed")

	if err = h.stop(); err != nil {
		t.Fatal(err)
	}
	h = e.servePersonal()
	later := remoteClient(t, h.base, device)
	if view := readChat(ctx, t, later, ada.ID); len(view.Turns) != 1 || view.Turns[0].Answer != "Hello Leo." || view.Turns[0].Outcome != "completed" {
		t.Fatalf("chat after restart = %s", dump(view))
	}
	saved, err := later.SendAssistantChat(ctx, ada.ID, message)
	if err != nil || !saved.Duplicate || !saved.Run.Saved || saved.Run.RunID != run.RunID || saved.Run.Text != "Hello Leo." || saved.Run.Status != wire.StatusEnded {
		t.Fatalf("resend after restart = %s, %v; want the saved turn", dump(saved), err)
	}
	conflicts("after restart", later)
	e.wantModelRequests(1)
}

func TestHostedAssistantTurnDeadWithItsHostIsReportedInterrupted(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.toolCall("l", "list", `{"path":"."}`)
	})
	a := createHosted(ctx, t, e.runtime(runtime.Seams{}), "ada")
	crashing := e.runtime(runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(crashed{})
		}
	}})
	func() {
		defer func() {
			if r := recover(); r != (crashed{}) {
				t.Fatalf("recovered %v, want the barrier's crash", r)
			}
		}()
		_, err := crashing.AssistantChat(ctx, a.ID, "look around", runtime.AgentRunOptions{})
		t.Fatalf("turn returned %v instead of crashing", err)
	}()

	h := e.servePersonal()
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	view := readChat(ctx, t, mac, a.ID)
	if len(view.Turns) != 1 || view.Turns[0].Outcome != "interrupted" {
		t.Fatalf("chat = %s, want an interrupted turn", dump(view))
	}
	snap, err := mac.Snapshot(ctx, view.Turns[0].RunID)
	if err != nil || !snap.Saved || snap.Status != wire.StatusEnded || snap.Result.Outcome != "interrupted" {
		t.Fatalf("snapshot = %s, %v", dump(snap), err)
	}
	e.wantModelRequests(1)
}

func TestStoppingAnAssistantCancelsOnlyItsTurn(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.awaitAbort()
		case 1:
			if s.wait(gate) {
				s.answer("Bob is done.")
			}
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	h := e.servePersonal()
	ada, bob := createHosted(ctx, t, h.rt, "ada"), createHosted(ctx, t, h.rt, "bob")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	first := say(ctx, t, mac, ada.ID, "to-ada", "Work")
	receive(ctx, t, e.f.dispatched)
	second := say(ctx, t, mac, bob.ID, "to-bob", "Work")
	receive(ctx, t, e.f.dispatched)

	stopped, err := mac.StopAssistantChat(ctx, ada.ID)
	if err != nil || len(stopped) != 1 || stopped[0].RunID != first.RunID {
		t.Fatalf("stop = %s, %v; want ada's turn", dump(stopped), err)
	}
	ended := follow(ctx, t, mac, first.RunID, client.Latest())
	if _, err = ended.end(ctx); err != nil {
		t.Fatal(err)
	}
	wantEnded(t, ended.view, first.RunID, "", "cancelled")
	if view := readChat(ctx, t, mac, ada.ID); len(view.Turns) != 1 || view.Turns[0].Outcome != "cancelled" {
		t.Fatalf("stopped chat = %s", dump(view))
	}
	if stopped, err = mac.StopAssistantChat(ctx, ada.ID); err != nil || len(stopped) != 0 {
		t.Fatalf("second stop = %s, %v; want nothing to stop", dump(stopped), err)
	}
	release(ctx, t, gate)
	endHostedTurn(ctx, t, mac, second.RunID, "Bob is done.")
}

func TestStoppingAnAssistantLeavesItsProjectWorkRunning(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("w", "start_work", `{"project":"garden","instructions":"plant"}`)
		case 1:
			s.answer("Started.")
		case 2:
			if s.wait(gate) {
				s.answer("Planted.")
			}
		case 3:
			s.answer("The garden is planted.")
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	h := e.servePersonal()
	project, err := h.rt.CreateProject(ctx, "garden")
	if err != nil {
		t.Fatal(err)
	}
	ada := addHostedAgent(ctx, t, h.rt, project.ID, "ada")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	run := say(ctx, t, mac, ada.ID, "plant", "Plant the garden")
	for range 3 {
		receive(ctx, t, e.f.dispatched) // the last is the project work
	}
	if stopped, stopErr := mac.StopAssistantChat(ctx, ada.ID); stopErr != nil || len(stopped) != 0 {
		t.Fatalf("stop after the turn = %s, %v; want the project work left alone", dump(stopped), stopErr)
	}
	release(ctx, t, gate)
	frames, err := observe(ctx, t, mac, run.RunID, client.After(0), nil).end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, fold(t, client.View{RunID: run.RunID}, frames), run.RunID, "Started.", "completed")
	var sessions []wire.ProjectSession
	for _, f := range frames {
		if f.Event != nil && f.Event.Kind == wire.EventProjectSession {
			sessions = append(sessions, *f.Event.ProjectSession)
		}
	}
	if len(sessions) != 2 || sessions[0].Project != "garden" || sessions[0].SourceRunID != run.RunID || sessions[0].Outcome != "" ||
		sessions[1].RunID != sessions[0].RunID || sessions[1].Outcome != "completed" {
		t.Fatalf("project sessions = %s", dump(sessions))
	}
	view := readChat(ctx, t, mac, ada.ID)
	if len(view.Turns) != 2 || len(view.Turns[0].ProjectWork) != 1 || view.Turns[0].ProjectWork[0].Outcome != "completed" || view.Turns[1].Answer != "The garden is planted." {
		t.Fatalf("chat = %s", dump(view))
	}
}

func TestHostedAssistantRefusals(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		if s.wait(gate) {
			s.answer("elsewhere")
		}
	})
	h := e.servePersonal()
	ada := createHosted(ctx, t, h.rt, "ada")
	mac := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	const unknown = "00000000000000000000000000000000"
	_, err := mac.AssistantChat(ctx, unknown)
	wantCode(t, "read unknown", err, wire.CodeUnknownAssistant)
	_, err = mac.SendAssistantChat(ctx, unknown, wire.AssistantChatRequest{RequestID: "x", Prompt: "Hi"})
	wantCode(t, "send unknown", err, wire.CodeUnknownAssistant)
	_, err = mac.StopAssistantChat(ctx, unknown)
	wantCode(t, "stop unknown", err, wire.CodeUnknownAssistant)
	_, err = mac.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "x"})
	wantCode(t, "empty message", err, wire.CodeInvalidRequest)
	_, err = mac.Start(ctx, wire.StartRequest{RequestID: runtime.AssistantChatRequestPrefix + "x", Prompt: "Hi"})
	wantCode(t, "reserved request ID", err, wire.CodeInvalidRequest)

	// A turn another process owns is not this host's to stop.
	done := make(chan error, 1)
	go func() {
		_, chatErr := e.runtime(runtime.Seams{}).AssistantChat(ctx, ada.ID, "Hi", runtime.AgentRunOptions{})
		done <- chatErr
	}()
	receive(ctx, t, e.f.dispatched)
	_, err = mac.StopAssistantChat(ctx, ada.ID)
	wantCode(t, "stop elsewhere", err, wire.CodeNotOwner)
	release(ctx, t, gate)
	if err = receive(ctx, t, done); err != nil {
		t.Fatal(err)
	}
	e.wantModelRequests(1)
}

func TestInMemoryHostHasNoAssistants(t *testing.T) {
	ctx := testCtx(t)
	path, _, _ := setup(t, hosted.Options{}, []string{"unused"})
	c := client.New(path)
	_, err := c.Assistants(ctx)
	wantCode(t, "list", err, wire.CodeInvalidRequest)
	_, err = c.StopAssistantChat(ctx, "any")
	wantCode(t, "stop", err, wire.CodeInvalidRequest)
}

func TestStoppingAnAssistantCatchesATurnNotYetAccepted(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(int, *somaSession) { t.Error("the stopped turn reached the model") })
	entered, proceed := make(chan struct{}), make(chan struct{})
	rt := e.runtime(runtime.Seams{Barrier: func(name string) {
		if name == "before-input" {
			close(entered)
			<-proceed
		}
	}})
	th := serveHost(t, e.path, hosted.Options{Runtime: rt, Remote: &hosted.RemoteConfig{Address: "127.0.0.1:0"}})
	ada := createHosted(ctx, t, rt, "ada")
	mac := remoteClient(t, "https://"+th.host.RemoteAddr(), e.pairDevice(ctx, "mac"))
	runs := subscribe(ctx, t, mac)
	send(ctx, t, runs, wire.ClientMessage{Type: wire.MessageSubscribe, Runs: true})
	next(ctx, t, runs)

	sent, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		defer close(sent)
		_, _ = mac.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "one", Prompt: "Work"}) // refused or cancelled
	}()
	receive(ctx, t, entered)
	go func() {
		_, err := mac.StopAssistantChat(ctx, ada.ID)
		stopped <- err
	}()
	next(ctx, t, runs) // the host cancelled the starting turn
	close(proceed)
	if err := receive(ctx, t, stopped); err != nil {
		t.Fatal(err)
	}
	receive(ctx, t, sent)
	if view := readChat(ctx, t, mac, ada.ID); len(view.Turns) > 0 && view.Turns[0].Outcome != "cancelled" {
		t.Fatalf("chat = %s", dump(view))
	}
}
