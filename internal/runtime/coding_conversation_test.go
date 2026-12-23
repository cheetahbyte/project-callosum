package runtime_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/computer/control"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestCodingConversationNameAndCheckoutVisibleAtAcceptance(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	createProject(t, rt)
	gateway := newScripted(t, func(_ int, _ wire.Request) string { return answer("done") })
	var accepted runtime.Accepted
	req := runtime.Request{RequestID: "new-conversation", Prompt: "initial request", Model: gateway.model(), Name: "Named conversation", Placement: runtime.SessionPlacement{Worktree: true, Branch: "named-conversation"}}
	_, err := rt.Run(deadline(t), req, func(e runtime.Event) {
		if e.Accepted == nil {
			return
		}
		accepted = *e.Accepted
		view, err := rt.ReadThreads(t.Context())
		if err != nil || len(view.Threads) != 1 || view.Threads[0].Title != "Named conversation" || view.Threads[0].Workspace != accepted.Workspace || accepted.Workspace == dir || accepted.Workspace == "" {
			t.Errorf("accepted=%+v threads=%+v err=%v", accepted, view, err)
		}
	})
	if err != nil || accepted.ConversationID == "" {
		t.Fatalf("accepted=%+v err=%v", accepted, err)
	}
	_, err = rt.Run(deadline(t), req, nil)
	var refused *runtime.RefusalError
	if !errors.As(err, &refused) || refused.Reason != runtime.RefusedDuplicate || refused.RunID != accepted.RunID {
		t.Fatalf("duplicate = %v", err)
	}
	fresh := runtime.New(runtime.Options{DataDir: data, Workspace: accepted.Workspace})
	if _, resumeErr := fresh.Run(deadline(t), runtime.Request{Prompt: "next request", Conversation: accepted.ConversationID, Model: inference.Config{Endpoint: gateway.model().Endpoint, Token: gateway.model().Token}}, nil); resumeErr != nil {
		t.Fatal(resumeErr)
	}
	requests := gateway.requests()
	if len(requests) != 2 || requests[1].Model != requests[0].Model || lastText(requests[1]) != "next request" {
		t.Fatalf("requests: %+v", requests)
	}
}

func TestCodingConversationStartedThroughAssignWorkResumesAsOrdinaryConversation(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	commitFixture(t, dir)
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	gateway := newScripted(t, func(_ int, _ wire.Request) string { return answer("done") })
	run, _, err := rt.AssignWork(deadline(t), p.ID, a.ID, "Just the starting message", runtime.AgentRunOptions{Name: "Assistant launch", Machine: "local", Model: gateway.model()})
	if err != nil {
		t.Fatal(err)
	}
	fresh := runtime.New(runtime.Options{DataDir: data, Workspace: dir})
	threads, err := fresh.ReadThreads(t.Context())
	if err != nil || len(threads.Threads) != 1 || threads.Threads[0].Title != "Assistant launch" || threads.Threads[0].ID != run.ConversationID {
		t.Fatalf("threads: %+v (%v)", threads, err)
	}
	if _, resumeErr := fresh.Run(deadline(t), runtime.Request{Prompt: "the next turn", Conversation: threads.Threads[0].ID, NextTurn: true, Model: inference.Config{Endpoint: gateway.model().Endpoint, Token: gateway.model().Token}}, nil); resumeErr != nil {
		t.Fatal(resumeErr)
	}
	turns, err := fresh.Turns(t.Context(), run.ConversationID)
	if err != nil || len(turns) != 2 || turns[0].Prompt != "Just the starting message" || turns[1].Prompt != "the next turn" {
		t.Fatalf("turns: %+v (%v)", turns, err)
	}
	if got := lastText(gateway.requests()[0]); got != "Just the starting message" {
		t.Fatalf("first user prompt: %q", got)
	}
}

func TestCodingConversationRefusesUnavailableMachine(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(_ int, _ wire.Request) string { return answer("unexpected") })
	_, err := rt.Run(deadline(t), runtime.Request{Prompt: "do not run locally", Machine: "missing/workspace", Model: gateway.model()}, nil)
	var invalid *inference.InputError
	if !errors.As(err, &invalid) || invalid.Field != "machine" || len(gateway.requests()) != 0 {
		t.Fatalf("got %v and %d gateway requests", err, len(gateway.requests()))
	}
	threads, err := rt.ReadThreads(t.Context())
	if err != nil || len(threads.Threads) != 0 {
		t.Fatalf("unexpected threads: %+v (%v)", threads, err)
	}
}

func TestCodingConversationPinsResolvedMachineAcrossOrdinaryResume(t *testing.T) {
	h := newComputerHost(t)
	pairedID := h.connectNative(t, "coding-target", t.TempDir(), nil)
	// Keep the fixture's Unix socket short (macOS limits paths to 103 bytes).
	data, err := os.MkdirTemp("", "s") //nolint:usetesting // Keep the socket path below the macOS limit.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(data) })
	computers := filepath.Join(data, "computers")
	if mkdirErr := os.Mkdir(computers, 0o700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(computers, control.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	controlCtx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = control.Serve(controlCtx, ln, h.hub, h.addr) }()
	t.Cleanup(func() { stop(); <-done })
	opts := runtime.Options{DataDir: data, Workspace: h.workspace}
	rt := runtime.New(opts)
	p := createProject(t, rt)
	a := createAssistant(t, rt, "ada")
	addAgent(t, rt, p.ID, a.ID)
	if prefErr := rt.SetMachinePreference("testing", pairedID+"/"+remoteWorkspace); prefErr != nil {
		t.Fatal(prefErr)
	}
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		names := toolNames(req)
		if !slices.Contains(names, "computer_shell") || slices.Contains(names, "shell") || slices.Contains(names, "computer_discover") {
			t.Errorf("tools not pinned: %v", names)
		}
		return answer("done")
	})
	run, _, err := rt.AssignWork(deadline(t), p.ID, a.ID, "first", runtime.AgentRunOptions{Model: gateway.model(), Machine: "testing"})
	if err != nil {
		t.Fatal(err)
	}
	fresh := runtime.New(opts)
	if prefErr := fresh.SetMachinePreference("testing", "local"); prefErr != nil {
		t.Fatal(prefErr)
	}
	resume := runtime.Request{Prompt: "resume", Conversation: run.ConversationID, Model: gateway.model()}
	if _, resumeErr := fresh.Run(deadline(t), resume, nil); resumeErr != nil {
		t.Fatal(resumeErr)
	}
	stop()
	<-done
	if _, err = fresh.Run(deadline(t), resume, nil); err == nil || len(gateway.requests()) != 2 {
		t.Fatalf("offline resume: %v; model calls: %d", err, len(gateway.requests()))
	}
}
