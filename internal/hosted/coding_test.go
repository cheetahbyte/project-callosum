//go:build darwin || linux

package hosted_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func codingRepo(t *testing.T, dir string) {
	t.Helper()
	initRepo := exec.CommandContext(t.Context(), "git", "init", "-q")
	initRepo.Dir = dir
	if out, err := initRepo.CombinedOutput(); err != nil {
		t.Fatalf("git init: %s (%v)", out, err)
	}
	commit := exec.CommandContext(t.Context(), "git", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-q", "--allow-empty", "-m", "initial")
	commit.Dir = dir
	if out, err := commit.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %s (%v)", out, err)
	}
}

func TestHostedCodingCheckoutSurvivesDisconnectAndHostRestart(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n != 0 || s.wait(gate) {
			s.answer("Done.")
		}
	})
	codingRepo(t, e.workspace)
	rt := e.runtime(runtime.Seams{})
	if _, err := rt.CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	h := e.serve(rt)
	a := client.New(e.path)
	input := wire.StartRequest{RequestID: "coding", Prompt: "work", Workspace: e.workspace, Worktree: true, Revision: "HEAD", Branch: "topic", Name: "Review", Machine: "local"}
	first, err := a.Start(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	run := first.Run
	if run.Workspace == "" || run.Workspace == e.workspace || run.OwnerWorkspace != e.workspace || run.ConversationID == "" {
		t.Fatalf("start = %+v", first)
	}
	git := exec.CommandContext(ctx, "git", "branch", "--show-current")
	git.Dir = run.Workspace
	if out, gitErr := git.Output(); gitErr != nil || string(out) != "topic\n" {
		t.Fatalf("checkout branch = %q, %v", out, gitErr)
	}
	_, err = observe(ctx, t, a, run.RunID, client.Latest(), func(wire.Frame) bool { return true }).end(ctx)
	if !errors.Is(err, errStop) {
		t.Fatalf("disconnect = %v", err)
	}
	b := client.New(e.path)
	dup, err := b.Start(ctx, input)
	if err != nil || !dup.Duplicate || dup.Run.RunID != run.RunID || dup.Run.Workspace != run.Workspace {
		t.Fatalf("retry = %+v, %v", dup, err)
	}
	for _, mutate := range []func(*wire.StartRequest){
		func(s *wire.StartRequest) { s.Name = "Different" }, func(s *wire.StartRequest) { s.Branch = "other" }, func(s *wire.StartRequest) { s.Revision = "HEAD~1" }, func(s *wire.StartRequest) { s.Worktree = false }, func(s *wire.StartRequest) { s.Machine = "development" },
	} {
		changed := input
		mutate(&changed)
		_, retryErr := b.Start(ctx, changed)
		wantCode(t, "changed placement retry", retryErr, wire.CodeRequestConflict)
	}
	release(ctx, t, gate)
	endHostedTurn(ctx, t, b, run.RunID, "Done.")
	if stopErr := h.stop(); stopErr != nil {
		t.Fatal(stopErr)
	}
	e.serve(e.runtime(runtime.Seams{}))
	c := client.New(e.path)
	saved, err := c.Snapshot(ctx, run.RunID)
	if err != nil || !saved.Saved || saved.Workspace != run.Workspace || saved.OwnerWorkspace != e.workspace || saved.Text != "Done." {
		t.Fatalf("saved snapshot = %+v, %v", saved, err)
	}
	dup, err = c.Start(ctx, input)
	if err != nil || !dup.Duplicate || dup.Run.RunID != run.RunID {
		t.Fatalf("durable retry = %+v, %v", dup, err)
	}
	changed := input
	changed.Branch = "not-topic"
	_, err = c.Start(ctx, changed)
	wantCode(t, "changed durable retry", err, wire.CodeRequestConflict)
	next, err := c.Start(ctx, wire.StartRequest{RequestID: "continue", Prompt: "Continue", Workspace: e.workspace, ConversationID: run.ConversationID, ExpectedRunID: run.RunID})
	if err != nil || next.Run.Workspace != run.Workspace || next.Run.ConversationID != run.ConversationID || next.Run.FollowsRunID != run.RunID {
		t.Fatalf("continue = %+v, %v", next, err)
	}
	endHostedTurn(ctx, t, c, next.Run.RunID, "Done.")
	e.wantModelRequests(2)
}

func TestHostedCodingPlacementDoesNotWidenPairedAuthority(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) { s.start(); s.answer("Done.") })
	codingRepo(t, e.workspace)
	rt := e.runtime(runtime.Seams{})
	if _, err := rt.CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	h := serveRemote(t, hosted.Options{Runtime: rt}, hosted.RemoteOptions{})
	paired, _ := h.pair("paired")
	input := wire.StartRequest{RequestID: "coding", Prompt: "work", Worktree: true}
	_, err := paired.Start(ctx, input)
	wantCode(t, "remote placement", err, wire.CodeInvalidRequest)
	local := client.New(h.sock)
	turn, err := local.Start(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	_, err = paired.Snapshot(ctx, turn.Run.RunID)
	wantCode(t, "remote child snapshot", err, wire.CodeUnknownRun)
	_, err = paired.Start(ctx, wire.StartRequest{RequestID: "continue", Prompt: "Continue", ConversationID: turn.Run.ConversationID})
	if err == nil {
		t.Fatal("paired client resumed a child checkout")
	}
	endHostedTurn(ctx, t, local, turn.Run.RunID, "Done.")
	e.wantModelRequests(1)
}

func TestHostedDiagnosticsStayOnLocalSocket(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("write", "write", `{"path":"private-preview.txt","content":"hello"}`)
			return
		}
		s.answer("Done.")
	})
	if err := os.WriteFile(filepath.Join(e.workspace, "AGENTS.md"), []byte("Guidance for tests."), 0o600); err != nil {
		t.Fatal(err)
	}
	h := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	local := client.New(h.sock)
	paired, _ := h.pair("paired")
	run := start(ctx, t, local, "diagnostic", "work")
	localFrames := collectAll(ctx, t, local, run.RunID, client.After(0))
	var guidance *wire.Diagnostic
	var sawSettings, sawOperation bool
	for _, frame := range localFrames {
		if frame.Event == nil || frame.Event.Kind != wire.EventDiagnostic {
			continue
		}
		d := frame.Event.Diagnostic
		switch d.Kind {
		case "guidance":
			guidance = d
		case "settings":
			sawSettings = d.Settings != nil && d.Settings.Model.Value == "test-model" && d.Settings.EndpointSource == "env"
		case "activity":
			if d.Activity != nil && d.Activity.Operation != nil && d.Activity.Operation.Path == "private-preview.txt" {
				sawOperation = true
			}
		}
	}
	if guidance == nil || !guidance.Loaded || guidance.Path != "AGENTS.md" {
		t.Fatalf("local guidance = %+v", guidance)
	}
	if !sawSettings || !sawOperation {
		t.Fatalf("local diagnostics: settings=%t preview=%t", sawSettings, sawOperation)
	}
	snap, err := local.Snapshot(ctx, run.RunID)
	if err != nil || len(snap.Diagnostics) == 0 {
		t.Fatalf("local snapshot = %+v, %v", snap, err)
	}
	remoteSnap, err := paired.Snapshot(ctx, run.RunID)
	if err != nil || len(remoteSnap.Diagnostics) != 0 {
		t.Fatalf("paired snapshot = %+v, %v", remoteSnap, err)
	}
	remoteFrames := collectAll(ctx, t, paired, run.RunID, client.After(0))
	if len(localFrames) != len(remoteFrames) {
		t.Fatalf("frame counts changed: %d != %d", len(localFrames), len(remoteFrames))
	}
	for n, frame := range remoteFrames {
		if frame.Cursor != localFrames[n].Cursor || frame.Event == nil || frame.Event.Kind == wire.EventDiagnostic || frame.Event.Diagnostic != nil {
			t.Fatalf("paired frame = %+v", frame)
		}
	}
}
