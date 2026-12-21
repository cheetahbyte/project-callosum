//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestHostedProjectAgentTurnSurvivesDisconnect(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.answer("Direct work.")
		case 1:
			if s.wait(gate) {
				s.answer("Agent work.")
			}
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	rt := e.runtime(runtime.Seams{})
	h := e.serve(rt)
	project, err := rt.CreateProject(ctx, "project")
	if err != nil {
		t.Fatal(err)
	}
	ada := addHostedAgent(ctx, t, rt, project.ID, "ada")
	bob := addHostedAgent(ctx, t, rt, project.ID, "bob")
	// Use the ordinary start path for the first turn and wait for it to settle.
	a := client.New(e.path)
	first := start(ctx, t, a, "direct", "Start the work.")
	endHostedTurn(ctx, t, a, first.RunID, "Direct work.")
	req := wire.AgentTurnRequest{ProjectID: project.ID, AssistantID: ada.ID, StartRequest: wire.StartRequest{
		RequestID: "agent-turn", ConversationID: first.ConversationID, ExpectedRunID: first.RunID, Prompt: "Continue the work.",
	}}
	_, err = a.AgentTurn(ctx, req)
	wantCode(t, "agent cannot implicitly take over", err, wire.CodeNotResponsible)
	takeOverForHostedTurn(ctx, t, rt, project.ID, ada.ID, first.ConversationID)
	stale := req
	stale.ExpectedRunID = first.ConversationID
	_, err = a.AgentTurn(ctx, stale)
	wantCode(t, "stale agent turn", err, wire.CodeStaleRevision)
	turn, err := a.AgentTurn(ctx, req)
	if err != nil || turn.Duplicate || turn.Run.RunID == first.RunID || turn.Run.ConversationID != first.ConversationID {
		t.Fatalf("agent turn = %+v, %v", turn, err)
	}
	runID := turn.Run.RunID
	// End the initiating client's subscription while the model is gated.
	_, err = observe(ctx, t, a, runID, client.Latest(), func(wire.Frame) bool { return true }).end(ctx)
	if !errors.Is(err, errStop) {
		t.Fatalf("disconnect = %v", err)
	}
	b := client.New(e.path)
	if ids := listed(ctx, t, b); len(ids) != 1 || ids[0] != runID {
		t.Fatalf("after disconnect, active runs = %v", ids)
	}
	wantAgentReplay(ctx, t, b, req, runID)
	busy := req
	busy.RequestID = "another-turn"
	_, err = b.AgentTurn(ctx, busy)
	wantCode(t, "new agent turn while busy", err, wire.CodeConversationBusy)
	release(ctx, t, gate)
	endHostedTurn(ctx, t, b, runID, "Agent work.")
	attribution, err := rt.ConversationAttribution(ctx, first.ConversationID)
	if err != nil || attribution.HolderID != ada.ID || len(attribution.Runs) != 2 {
		t.Fatalf("attribution = %+v, %v", attribution, err)
	}
	for _, r := range attribution.Runs {
		switch r.RunID {
		case first.RunID:
			if r.AssistantID != "" {
				t.Fatalf("direct work reattributed: %+v", r)
			}
		case runID:
			if r.AssistantID != ada.ID {
				t.Fatalf("agent work attribution: %+v", r)
			}
		default:
			t.Fatalf("unexpected attribution: %+v", r)
		}
	}
	takeOverForHostedTurn(ctx, t, rt, project.ID, bob.ID, first.ConversationID)
	if stopErr := h.stop(); stopErr != nil {
		t.Fatal(stopErr)
	}
	e.serve(e.runtime(runtime.Seams{}))
	c := client.New(e.path)
	wantAgentReplay(ctx, t, c, req, runID)
	req.AssistantID = bob.ID
	_, err = c.AgentTurn(ctx, req)
	wantCode(t, "accepted ID cannot change target", err, wire.CodeRequestConflict)
	e.wantModelRequests(2)
}

func TestRemoteCannotSelectProjectAgent(t *testing.T) {
	rt := runtime.New(runtime.Options{DataDir: t.TempDir(), Workspace: t.TempDir()})
	h := serveRemote(t, hosted.Options{Runtime: rt}, hosted.RemoteOptions{})
	paired, _ := h.pair("paired")
	_, err := paired.AgentTurn(testCtx(t), wire.AgentTurnRequest{})
	var refused *client.Error
	if !errors.As(err, &refused) || refused.Status != http.StatusNotFound {
		t.Fatalf("remote agent turn = %v", err)
	}
}

func addHostedAgent(ctx context.Context, t *testing.T, rt *runtime.Runtime, project, name string) runtime.Assistant {
	t.Helper()
	assistant, err := rt.CreateAssistant(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, addErr := rt.AddProjectAgent(ctx, project, assistant.ID); addErr != nil {
		t.Fatal(addErr)
	}
	return assistant
}

func takeOverForHostedTurn(ctx context.Context, t *testing.T, rt *runtime.Runtime, project, agent, conversation string) {
	t.Helper()
	if _, err := rt.TakeOver(ctx, project, agent, conversation); err != nil {
		t.Fatal(err)
	}
}

func endHostedTurn(ctx context.Context, t *testing.T, c *client.Client, id, answer string) {
	t.Helper()
	frames, err := follow(ctx, t, c, id, client.Latest()).end(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, fold(t, client.View{}, frames), id, answer, "completed")
}

func wantAgentReplay(ctx context.Context, t *testing.T, c *client.Client, req wire.AgentTurnRequest, id string) {
	t.Helper()
	prior, err := c.AgentTurn(ctx, req)
	if err != nil || !prior.Duplicate || prior.Run.RunID != id {
		t.Fatalf("agent turn retry = %+v, %v; want %s", prior, err, id)
	}
}
