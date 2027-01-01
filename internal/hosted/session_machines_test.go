//go:build darwin || linux

package hosted_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/computer"
	"github.com/cheetahbyte/project-callosum/internal/computer/control"
	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

type sessionComputer struct {
	id, dir string
	stop    func()
}

type sessionHub struct {
	t    *testing.T
	hub  *computer.Hub
	addr string
}

func serveSessionHub(t *testing.T, e *durableEnv) *sessionHub {
	t.Helper()
	e.dataDir = shortDir(t)
	state := filepath.Join(e.dataDir, "computers")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	hub, err := computer.OpenHub(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(state, control.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	served, controlled := make(chan struct{}), make(chan struct{})
	go func() { defer close(served); _ = hub.Serve(ctx, ln) }()
	go func() { defer close(controlled); _ = control.Serve(ctx, admin, hub, ln.Addr().String()) }()
	t.Cleanup(func() { cancel(); <-served; <-controlled })
	return &sessionHub{t: t, hub: hub, addr: ln.Addr().String()}
}

func (h *sessionHub) connect(ctx context.Context, name string) sessionComputer {
	h.t.Helper()
	token, err := h.hub.NewPairing(name, h.addr, time.Minute)
	if err != nil {
		h.t.Fatal(err)
	}
	state, dir := h.t.TempDir(), h.t.TempDir()
	id, err := computer.Pair(ctx, state, token)
	if err != nil {
		h.t.Fatal(err)
	}
	agentCtx, cancel := context.WithCancel(h.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = computer.RunAgent(agentCtx, computer.AgentConfig{StateDir: state, MinBackoff: 10 * time.Millisecond, Native: true, Workspaces: map[string]string{"docs": dir}})
	}()
	stop := func() { cancel(); <-done }
	h.t.Cleanup(stop)
	h.await(ctx, id, true)
	return sessionComputer{id: id, dir: dir, stop: stop}
}

func (h *sessionHub) await(ctx context.Context, id string, connected bool) {
	h.t.Helper()
	for {
		if slices.ContainsFunc(h.hub.Computers(), func(c computer.ComputerInfo) bool { return c.ID == id && c.Connected == connected }) {
			return
		}
		select {
		case <-ctx.Done():
			h.t.Fatalf("Computer %s connected != %t", id, connected)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func wantFile(t *testing.T, dir, name string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, name))
	if got := err == nil; got != want {
		t.Errorf("%s in %s: present = %t, want %t", name, dir, got, want)
	}
}

func TestPairedClientRunsAndResumesOnExactComputer(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.toolCall("one", "computer_shell", `{"command":"printf one > first.txt"}`)
		case 2:
			s.toolCall("two", "computer_shell", `{"command":"printf two > second.txt"}`)
		case 4:
			s.text("working")
			s.wait(gate)
		default:
			s.answer("Done.")
		}
	})
	hub := serveSessionHub(t, e)
	target, other := hub.connect(ctx, "same name"), hub.connect(ctx, "same name")
	h := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	paired, enrollment := h.pair("desktop")

	machines, err := paired.SessionMachines(ctx)
	if err != nil || len(machines) != 2 {
		t.Fatalf("machines = %+v, %v", machines, err)
	}
	for _, c := range []sessionComputer{target, other} {
		if !slices.Contains(machines, runtime.SessionMachine{ID: c.id, Name: "same name", Workspace: "docs", Connected: true}) {
			t.Errorf("machines = %+v, missing %s", machines, c.id)
		}
	}

	selector := target.id + "/docs"
	first, err := paired.Start(ctx, wire.StartRequest{RequestID: "first", Prompt: "work", Workspace: e.workspace, Machine: selector})
	if err != nil {
		t.Fatal(err)
	}
	var shell bool
	for _, f := range collectAll(ctx, t, paired, first.Run.RunID, client.After(0)) {
		if f.Event != nil && f.Event.Tool != nil && f.Event.Tool.Name == "computer_shell" && f.Event.Tool.Phase == "finished" {
			shell = true
		}
	}
	if !shell {
		t.Error("the paired client did not observe the Computer operation")
	}

	reconnected := remoteClient(t, h.base, enrollment)
	view, err := reconnected.Thread(ctx, first.Run.ConversationID)
	if err != nil || view.Machine != selector {
		t.Fatalf("reopened machine = %q, %v; want %q", view.Machine, err, selector)
	}
	second, err := reconnected.Start(ctx, wire.StartRequest{RequestID: "second", Prompt: "again", ConversationID: view.ID, ExpectedRunID: first.Run.RunID, Machine: view.Machine})
	if err != nil || second.Run.ConversationID != view.ID {
		t.Fatalf("resume = %+v, %v", second, err)
	}
	collectAll(ctx, t, reconnected, second.Run.RunID, client.Latest())
	for _, name := range []string{"first.txt", "second.txt"} {
		wantFile(t, target.dir, name, true)
		wantFile(t, other.dir, name, false)
		wantFile(t, e.workspace, name, false)
	}

	third, err := reconnected.Start(ctx, wire.StartRequest{RequestID: "third", Prompt: "long", ConversationID: view.ID})
	if err != nil {
		t.Fatal(err)
	}
	observe(ctx, t, reconnected, third.Run.RunID, client.After(0), nil).untilText(ctx, "working")
	if _, cancelErr := reconnected.Cancel(ctx, third.Run.RunID); cancelErr != nil {
		t.Fatal(cancelErr)
	}
	collectAll(ctx, t, reconnected, third.Run.RunID, client.Latest())
	stopped, err := reconnected.Snapshot(ctx, third.Run.RunID)
	if err != nil || stopped.Result == nil || stopped.Result.Outcome != "cancelled" {
		t.Fatalf("stopped = %s, %v", dump(stopped), err)
	}

	_, err = reconnected.Start(ctx, wire.StartRequest{RequestID: "first", Prompt: "work", Machine: other.id + "/docs"})
	wantCode(t, "same request on another Computer", err, wire.CodeRequestConflict)

	target.stop()
	hub.await(ctx, target.id, false)
	machines, err = reconnected.SessionMachines(ctx)
	if err != nil || !slices.Contains(machines, runtime.SessionMachine{ID: target.id, Name: "same name"}) {
		t.Fatalf("after disconnect, machines = %+v, %v", machines, err)
	}
	for id, conversation := range map[string]string{"offline-new": "", "offline-resume": view.ID} {
		_, startErr := reconnected.Start(ctx, wire.StartRequest{RequestID: id, Prompt: "no fallback", ConversationID: conversation, Machine: selector})
		wantCode(t, id, startErr, wire.CodeInvalidRequest)
		if startErr == nil || !strings.Contains(startErr.Error(), "unavailable") {
			t.Errorf("%s = %v, want the unavailable Computer named", id, startErr)
		}
	}
	again, err := reconnected.Start(ctx, wire.StartRequest{RequestID: "first", Prompt: "work", Workspace: e.workspace, Machine: selector})
	if err != nil || !again.Duplicate || again.Run.RunID != first.Run.RunID {
		t.Errorf("resend while offline = %+v, %v; want the first run", again, err)
	}
	e.wantModelRequests(5)
}

func TestPairedClientStopsACommandRunningOnTheComputer(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("long", "computer_shell", `{"command":"echo $$ > pid.tmp && mv pid.tmp pid && exec sleep 60"}`)
			return
		}
		s.answer("Unexpected.")
	})
	hub := serveSessionHub(t, e)
	target := hub.connect(ctx, "target")
	h := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	paired, _ := h.pair("desktop")
	run, err := paired.Start(ctx, wire.StartRequest{RequestID: "long", Prompt: "work", Machine: target.id + "/docs"})
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	for raw == nil {
		if raw, err = os.ReadFile(filepath.Join(target.dir, "pid")); err != nil {
			raw = nil
			select {
			case <-ctx.Done():
				t.Fatal("the command never started on the Computer")
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = paired.Cancel(ctx, run.Run.RunID); err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, paired, run.Run.RunID, client.Latest())
	snap, err := paired.Snapshot(ctx, run.Run.RunID)
	if err != nil || snap.Result == nil || snap.Result.Outcome != "cancelled" {
		t.Fatalf("stopped = %s, %v", dump(snap), err)
	}
	for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		select {
		case <-ctx.Done():
			t.Fatal("the command outlived the stopped run")
		case <-time.After(10 * time.Millisecond):
		}
	}
	e.wantModelRequests(1)
}

func TestInMemoryHostRefusesMachineSelection(t *testing.T) {
	ctx := testCtx(t)
	h := serveRemote(t, hosted.Options{Run: newGated().run}, hosted.RemoteOptions{})
	paired, _ := h.pair("desktop")
	_, err := paired.SessionMachines(ctx)
	wantCode(t, "listing", err, wire.CodeInvalidRequest)
	for _, machine := range []string{"local", "computer/docs"} {
		_, err = paired.Start(ctx, wire.StartRequest{RequestID: "start", Prompt: "work", Machine: machine})
		wantCode(t, machine, err, wire.CodeInvalidRequest)
	}
}

func TestPairedClientLocalMachineUsesOnlyTheHostCheckout(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("write", "write", `{"path":"host.txt","content":"host"}`)
			return
		}
		s.answer("Done.")
	})
	hub := serveSessionHub(t, e)
	c := hub.connect(ctx, "idle")
	h := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	paired, _ := h.pair("desktop")
	run, err := paired.Start(ctx, wire.StartRequest{RequestID: "local", Prompt: "work", Machine: "local"})
	if err != nil {
		t.Fatal(err)
	}
	collectAll(ctx, t, paired, run.Run.RunID, client.Latest())
	wantFile(t, e.workspace, "host.txt", true)
	wantFile(t, c.dir, "host.txt", false)
	view, err := paired.Thread(ctx, run.Run.ConversationID)
	if err != nil || view.Machine != "local" {
		t.Fatalf("machine = %q, %v", view.Machine, err)
	}
}

func TestPairedMachineSelectionDoesNotAdmitOtherOptions(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(int, *somaSession) { t.Error("a refused start reached the model") })
	rt := e.runtime(runtime.Seams{})
	if err := os.MkdirAll(e.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := rt.SetMachinePreference("testing", "local"); err != nil {
		t.Fatal(err)
	}
	h := serveRemote(t, hosted.Options{Runtime: rt}, hosted.RemoteOptions{})
	paired, _ := h.pair("desktop")
	file := filepath.Join(e.workspace, "private")
	if err := os.WriteFile(file, []byte("private"), 0o600); err != nil {
		t.Fatal(err)
	}
	next := false
	for name, mutate := range map[string]func(*wire.StartRequest){
		"role":        func(s *wire.StartRequest) { s.Machine = "testing" },
		"malformed":   func(s *wire.StartRequest) { s.Machine = "computer/a/b" },
		"missing":     func(s *wire.StartRequest) { s.Machine = "missing/docs" },
		"name":        func(s *wire.StartRequest) { s.Name = "named" },
		"worktree":    func(s *wire.StartRequest) { s.Worktree = true },
		"revision":    func(s *wire.StartRequest) { s.Revision = "HEAD" },
		"branch":      func(s *wire.StartRequest) { s.Branch = "topic" },
		"skill":       func(s *wire.StartRequest) { s.Skill = "private" },
		"skills":      func(s *wire.StartRequest) { s.Skills = []string{"private"} },
		"attachments": func(s *wire.StartRequest) { s.Attachments = []string{file} },
		"mcp":         func(s *wire.StartRequest) { s.MCPServerFile = file },
		"requests":    func(s *wire.StartRequest) { s.MaxRequests = 1 },
		"calls":       func(s *wire.StartRequest) { s.MaxCalls = 1 },
		"retain":      func(s *wire.StartRequest) { s.Retain = true },
		"context":     func(s *wire.StartRequest) { s.MaxContextBytes = 1 << 20 },
		"ask":         func(s *wire.StartRequest) { s.AskDuring = "run" },
		"follow-up":   func(s *wire.StartRequest) { s.FollowUpDuring = "run" },
		"aside":       func(s *wire.StartRequest) { s.Aside = true },
		"handoff":     func(s *wire.StartRequest) { s.HandoffOf = "conversation" },
		"next turn":   func(s *wire.StartRequest) { s.NextTurn = &next },
	} {
		req := wire.StartRequest{RequestID: "refused", Prompt: "work", Machine: "local"}
		mutate(&req)
		_, err := paired.Start(ctx, req)
		wantCode(t, name, err, wire.CodeInvalidRequest)
	}
	_, err := paired.Start(ctx, wire.StartRequest{RequestID: "elsewhere", Prompt: "work", Machine: "local", Workspace: t.TempDir()})
	wantCode(t, "another workspace", err, wire.CodeWorkspaceMismatch)
	e.wantModelRequests(0)
}

func TestSessionMachinesNeedsALivePairedCredential(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(int, *somaSession) { t.Error("listing reached the model") })
	h := serveRemote(t, hosted.Options{Runtime: e.runtime(runtime.Seams{})}, hosted.RemoteOptions{})
	paired, enrollment := h.pair("desktop")
	if got, err := paired.SessionMachines(ctx); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("without Computers = %#v, %v", got, err)
	}
	var refused *client.Error
	if _, err := client.New(h.sock).SessionMachines(ctx); !errors.As(err, &refused) || refused.Status != http.StatusNotFound {
		t.Errorf("socket listing = %v, want not found", err)
	}
	forged := enrollment
	forged.Token = h.enroll("other").Token + "x"
	_, err := remoteClient(t, h.base, forged).SessionMachines(ctx)
	wantCode(t, "forged credential", err, wire.CodeUnauthenticated)
	if err = h.registry.Revoke(enrollment.Name); err != nil {
		t.Fatal(err)
	}
	_, err = paired.SessionMachines(ctx)
	wantCode(t, "revoked credential", err, wire.CodeRevoked)
}
