//go:build darwin || linux

package hosted_test

import (
	"errors"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestLocalChatDisconnectDoesNotCancel(t *testing.T) {
	for _, project := range []bool{false, true} {
		name := "assistant"
		if project {
			name = "project"
		}
		t.Run(name, func(t *testing.T) {
			ctx := testCtx(t)
			gate := make(chan struct{})
			e := newDurableEnv(t, func(_ int, s *somaSession) {
				s.start()
				if s.wait(gate) {
					s.answer("Finished while away.")
				}
			})
			rt := e.runtime(runtime.Seams{})
			e.serve(rt)
			p, err := rt.CreateProject(ctx, "atlas")
			if err != nil {
				t.Fatal(err)
			}
			a := addHostedAgent(ctx, t, rt, p.ID, "ada")
			req := wire.LocalChatRequest{AssistantID: a.ID, RequestID: "one", Prompt: "Test release"}
			if project {
				req.ProjectID = p.ID
			}
			c := client.New(e.path)
			started, err := c.LocalChat(ctx, req)
			if err != nil {
				t.Fatal(err)
			}
			id := started.Run.RunID
			_, err = observe(ctx, t, c, id, client.Latest(), func(wire.Frame) bool { return true }).end(ctx)
			if !errors.Is(err, errStop) {
				t.Fatalf("disconnect: %v", err)
			}
			c.CloseIdleConnections()
			other := client.New(e.path)
			defer other.CloseIdleConnections()
			replay, err := other.LocalChat(ctx, req)
			if err != nil || !replay.Duplicate || replay.Run.RunID != id {
				t.Fatalf("replay = %+v, %v", replay, err)
			}
			release(ctx, t, gate)
			endHostedTurn(ctx, t, other, id, "Finished while away.")
			e.wantModelRequests(1)
		})
	}
}
