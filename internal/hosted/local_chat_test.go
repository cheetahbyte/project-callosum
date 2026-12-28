//go:build darwin || linux

package hosted_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestLocalCommandPreviewIsPrivateAndTransient(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("w", "start_work", `{"project":"garden","instructions":"check"}`)
		case 2:
			s.toolCall("s", "shell", `{"command":"EXAMPLE_TOKEN=private-marker; while [ ! -f release ]; do sleep 0.1; done"}`)
		default:
			s.answer("Done.")
		}
	})
	h := e.servePersonal()
	project, err := h.rt.CreateProject(ctx, "garden")
	if err != nil {
		t.Fatal(err)
	}
	ada := addHostedAgent(ctx, t, h.rt, project.ID, "ada")
	local := client.New(e.path)
	paired := remoteClient(t, h.base, e.pairDevice(ctx, "mac"))
	if _, err = local.LocalChat(ctx, wire.LocalChatRequest{AssistantID: ada.ID, RequestID: "one", Prompt: "check"}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		receive(ctx, t, e.f.dispatched)
	}
	work := readChat(ctx, t, local, ada.ID).Turns[0].ProjectWork[0]
	for {
		commands, readErr := local.LocalCommands(ctx, work.RunID)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(commands) > 0 {
			if len(commands) != 1 || !strings.Contains(commands[0].Command, "while [ ! -f release ]") || strings.Contains(commands[0].Command, "private-marker") {
				t.Fatal("wrong shell preview")
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("no live preview")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err = paired.LocalCommands(ctx, work.RunID); err == nil {
		t.Fatal("paired client reached the local command route")
	}
	view, err := paired.AssistantProjectTurns(ctx, ada.ID, work.RunID)
	if err != nil || strings.Contains(dump(view), "release ]") {
		t.Fatalf("unexpected project transcript: %v", err)
	}
	if err = os.WriteFile(filepath.Join(e.workspace, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	receive(ctx, t, e.f.dispatched)
	if commands, readErr := local.LocalCommands(ctx, work.RunID); readErr != nil || len(commands) > 0 {
		t.Fatalf("command did not clear: %v", readErr)
	}
}
