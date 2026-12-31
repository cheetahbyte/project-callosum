//go:build darwin || linux

// Acceptance tests for the public client package: what a program outside the
// module sees when it directs a real durable host with a scripted model.
package hosted_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	callosum "github.com/cheetahbyte/project-callosum/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// newPublicEnv is a durable environment whose host serves the default socket.
func newPublicEnv(t *testing.T, step func(n int, s *somaSession)) *durableEnv {
	t.Helper()
	e := newDurableEnv(t, step)
	e.dataDir = shortDir(t)
	var err error
	if e.path, err = client.SocketPath(e.dataDir, e.workspace); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *durableEnv) open(ctx context.Context, opts callosum.Options) *callosum.Client {
	e.t.Helper()
	opts.Workspace, opts.DataDir = e.workspace, e.dataDir
	c, err := callosum.Open(ctx, opts)
	if err != nil {
		e.t.Fatalf("Open: %v", err)
	}
	e.t.Cleanup(c.Close)
	return c
}

// screen is a caller's state of one run: the view and the frames behind it.
type screen struct {
	view   callosum.View
	frames []callosum.Frame
}

// follow applies frames until the run ends or stop accepts one.
func (s *screen) follow(ctx context.Context, c *callosum.Client, runID string, from callosum.Position, stop func(callosum.Frame) bool) error {
	_, err := c.Follow(ctx, runID, from, func(f callosum.Frame) error {
		s.view.Apply(f)
		s.frames = append(s.frames, f)
		if stop != nil && stop(f) {
			return errStop
		}
		return nil
	})
	return err
}

func textIs(text string) func(callosum.Frame) bool {
	return func(f callosum.Frame) bool {
		return f.Event != nil && f.Event.Kind == callosum.EventText && f.Event.Text == text
	}
}

func isSnapshot(f callosum.Frame) bool { return f.Snapshot != nil }

func publicStart(ctx context.Context, t *testing.T, c *callosum.Client, req callosum.StartRequest) callosum.StartResponse {
	t.Helper()
	started, err := c.Start(ctx, req)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	return started
}

func wantScreen(t *testing.T, s *screen, runID, text, outcome string) {
	t.Helper()
	v := s.view
	if v.RunID != runID || v.Status != callosum.StatusEnded || v.Text != text || v.Result == nil || v.Result.Outcome != outcome {
		t.Errorf("view = %s, want run %s ended %s with %q", dump(v), runID, outcome, text)
	}
}

func TestPublicClientDetachesAndResumesWithoutASecondDispatch(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		switch n {
		case 0:
			s.start()
			if s.wait(gate) {
				s.toolCall("w1", "write", `{"path":"note","content":"x\n"}`)
			}
		case 1:
			scripted([]string{"one ", "two ", "three"}, gate)(s)
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	e.serve(e.runtime(runtime.Seams{}))
	first := e.open(ctx, callosum.Options{})
	req := callosum.StartRequest{RequestID: callosum.NewRequestID(), Prompt: "write the note"}
	started := publicStart(ctx, t, first, req)
	if started.Duplicate || started.Run.ConversationID == "" {
		t.Fatalf("started = %s, want a new run with its conversation", dump(started))
	}
	runID := started.Run.RunID

	var s screen
	detached := make(chan error, 1)
	go func() {
		detached <- s.follow(ctx, first, runID, callosum.Latest(), func(f callosum.Frame) bool {
			if isSnapshot(f) {
				gate <- struct{}{} // the tool call
				gate <- struct{}{} // the first fragment
			}
			return textIs("one ")(f)
		})
	}()
	if err := receive(ctx, t, detached); !errors.Is(err, errStop) {
		t.Fatalf("Follow = %v, want the deliberate detach", err)
	}
	var phases []string
	for _, f := range s.frames {
		if f.Event != nil && f.Event.Kind == callosum.EventTool && f.Event.Tool.Name == "write" {
			phases = append(phases, f.Event.Tool.Phase)
		}
	}
	if len(phases) < 2 || phases[0] != "started" || phases[len(phases)-1] != "finished" {
		t.Errorf("tool phases = %v, want started to finished", phases)
	}
	first.Close()
	release(ctx, t, gate) // "two " arrives while nobody watches

	second := e.open(ctx, callosum.Options{})
	active, err := second.ActiveRuns(ctx)
	if err != nil || len(active) != 1 || active[0].RunID != runID || active[0].Status != callosum.StatusActive {
		t.Errorf("active runs = %s, %v; want the detached run still working", dump(active), err)
	}
	again := publicStart(ctx, t, second, req)
	if !again.Duplicate || again.Run.RunID != runID {
		t.Errorf("resend = %s, want run %s as a duplicate", dump(again), runID)
	}
	changed := req
	changed.Prompt = "something else"
	if _, err = second.Start(ctx, changed); !callosum.IsCode(err, callosum.CodeRequestConflict) {
		t.Errorf("reused request ID = %v, want %s", err, callosum.CodeRequestConflict)
	}

	seen, last := len(s.frames), s.view.Cursor
	resumed := make(chan error, 1)
	go func() { resumed <- s.follow(ctx, second, runID, callosum.After(last), nil) }()
	release(ctx, t, gate)
	release(ctx, t, gate)
	if err = receive(ctx, t, resumed); err != nil {
		t.Fatalf("resumed Follow: %v", err)
	}
	for i, f := range s.frames[seen:] {
		if want := last + uint64(i) + 1; f.Event == nil || f.Cursor != want {
			t.Fatalf("resumed frame %d = %s, want the event at cursor %d", i, dump(f), want)
		}
	}
	wantScreen(t, &s, runID, "one two three", "completed")
	e.wantModelRequests(2)
}

func TestPublicClientReconnectsWithASnapshotOnceEventsAreGone(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"a", "b", "c", "d", "e", "f"}
	gate := make(chan struct{})
	e := newPublicEnv(t, func(_ int, s *somaSession) { scripted(parts, gate)(s) })
	serveHost(t, e.path, hosted.Options{Runtime: e.runtime(runtime.Seams{}), RetainEvents: 2})
	px := newProxy(t, e.path, nil)
	watcher := e.open(ctx, callosum.Options{})
	c := e.open(ctx, callosum.Options{Socket: px.path})
	started := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-window", Prompt: "spell"})

	var s, w screen
	atA, resume := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- s.follow(ctx, c, started.Run.RunID, callosum.Latest(), func(f callosum.Frame) bool {
			if textIs("a")(f) {
				close(atA)
				<-resume
			}
			return false
		})
	}()
	release(ctx, t, gate)
	receive(ctx, t, atA)
	atE := make(chan error, 1)
	go func() {
		atE <- w.follow(ctx, watcher, started.Run.RunID, callosum.Latest(), func(callosum.Frame) bool { return w.view.Text == "abcde" })
	}()
	for range 4 {
		release(ctx, t, gate)
	}
	if err := receive(ctx, t, atE); !errors.Is(err, errStop) {
		t.Fatal(err)
	}
	px.drop()
	close(resume)
	release(ctx, t, gate)
	release(ctx, t, gate)
	if err := receive(ctx, t, done); err != nil {
		t.Fatalf("Follow: %v", err)
	}
	snapshots := 0
	for _, f := range s.frames {
		if isSnapshot(f) {
			snapshots++
		}
	}
	if snapshots < 2 {
		t.Errorf("got %d snapshots, want another after the break", snapshots)
	}
	wantScreen(t, &s, started.Run.RunID, "abcdef", "completed")
	e.wantModelRequests(1)
}

func TestPublicClientSteersOnceAndOnlyCancelStopsARun(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			if s.wait(gate) {
				s.toolCall("w1", "write", `{"path":"note","content":"x\n"}`)
			}
			return
		}
		s.text("working ")
		s.awaitAbort()
	})
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	c := e.open(ctx, callosum.Options{})
	runID := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-steer", Prompt: "work"}).Run.RunID

	steer := callosum.SteerRequest{RequestID: "steer-1", Message: "change course"}
	steered, err := c.Steer(ctx, runID, steer)
	if err != nil || steered.Duplicate {
		t.Fatalf("Steer = %s, %v", dump(steered), err)
	}
	if again, steerErr := c.Steer(ctx, runID, steer); steerErr != nil || !again.Duplicate || again.SteeringID != steered.SteeringID {
		t.Errorf("resent Steer = %s, %v; want the same steering", dump(again), steerErr)
	}

	watch, detach := context.WithCancel(ctx)
	var s screen
	done := make(chan error, 1)
	go func() {
		done <- s.follow(watch, c, runID, callosum.Latest(), func(f callosum.Frame) bool {
			if textIs("working ")(f) {
				detach()
			}
			return false
		})
	}()
	release(ctx, t, gate)
	if err = receive(ctx, t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("Follow = %v, want context.Canceled", err)
	}
	if run, runErr := c.Run(ctx, runID); runErr != nil || run.Status != callosum.StatusActive {
		t.Errorf("after detaching the run is %s, %v; want it active", dump(run), runErr)
	}

	stopped, err := c.Cancel(ctx, runID)
	if err != nil || stopped.Status == callosum.StatusActive {
		t.Fatalf("Cancel = %s, %v; want it stopping or ended", dump(stopped), err)
	}
	if err = s.follow(ctx, c, runID, callosum.After(s.view.Cursor), nil); err != nil {
		t.Fatal(err)
	}
	wantScreen(t, &s, runID, "working ", "cancelled")
	if _, err = c.Steer(ctx, runID, callosum.SteerRequest{RequestID: "steer-2", Message: "late"}); !callosum.IsCode(err, callosum.CodeNotSteerable) {
		t.Errorf("late Steer = %v, want %s", err, callosum.CodeNotSteerable)
	}
	conversation, err := c.Conversation(ctx, s.view.ConversationID)
	if err != nil || len(conversation.Turns) != 1 || len(conversation.Turns[0].Steering) != 1 ||
		conversation.Turns[0].Steering[0].Content != steer.Message || conversation.Turns[0].Steering[0].State != "delivered" {
		t.Errorf("transcript = %s, %v; want one delivered steering", dump(conversation), err)
	}
}

func TestPublicClientContinuesASavedConversationAfterAHostRestart(t *testing.T) {
	ctx := testCtx(t)
	answers := []string{"First answer.", "Second answer."}
	e := newPublicEnv(t, func(n int, s *somaSession) {
		if n >= len(answers) {
			t.Errorf("unexpected model request %d", n)
			return
		}
		s.start()
		s.answer(answers[n])
	})
	host := e.serve(e.runtime(runtime.Seams{}))
	c := e.open(ctx, callosum.Options{})
	req := callosum.StartRequest{RequestID: "req-one", Prompt: "Ask one"}
	started := publicStart(ctx, t, c, req)
	var s screen
	if err := s.follow(ctx, c, started.Run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	if err := host.stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(ctx, req); !errors.Is(err, callosum.ErrUnavailable) {
		t.Errorf("Start without a host = %v, want ErrUnavailable", err)
	}
	e.serve(e.runtime(runtime.Seams{}))

	if now, err := c.Ping(ctx); err != nil || now.InstanceID == c.Host().InstanceID {
		t.Errorf("host = %s, %v; want a new instance", dump(now), err)
	}
	if again := publicStart(ctx, t, c, req); !again.Duplicate || again.Run.RunID != started.Run.RunID {
		t.Errorf("resend after the restart = %s, want the first run", dump(again))
	}
	if err := s.follow(ctx, c, started.Run.RunID, callosum.After(s.view.Cursor), nil); err != nil || !s.view.Saved {
		t.Errorf("resume after the restart = %s, %v; want the saved run", dump(s.view), err)
	}
	wantScreen(t, &s, started.Run.RunID, answers[0], "completed")

	list, err := c.Conversations(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("conversations = %s, %v; want one", dump(list), err)
	}
	saved := list[0]
	if saved.ID != started.Run.ConversationID || saved.Workspace != e.workspace || saved.Title != "Ask one" || saved.State != "completed" || saved.Updated.IsZero() {
		t.Errorf("listed = %s", dump(saved))
	}

	next := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-two", Prompt: "Ask two", ConversationID: saved.ID, ExpectedRunID: started.Run.RunID})
	var s2 screen
	if err = s2.follow(ctx, c, next.Run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	wantScreen(t, &s2, next.Run.RunID, answers[1], "completed")
	conversation, err := c.Conversation(ctx, saved.ID)
	if err != nil || conversation.ID != saved.ID || len(conversation.Turns) != 2 {
		t.Fatalf("transcript = %s, %v; want two turns", dump(conversation), err)
	}
	for i, prompt := range []string{"Ask one", "Ask two"} {
		if turn := conversation.Turns[i]; turn.Prompt != prompt || turn.Answer != answers[i] || turn.Outcome != "completed" || turn.StartedAt.IsZero() {
			t.Errorf("turn %d = %s", i, dump(turn))
		}
	}
	if latest, latestErr := c.LatestRun(ctx, saved.ID); latestErr != nil || latest.RunID != next.Run.RunID {
		t.Errorf("latest run = %s, %v; want %s", dump(latest), latestErr, next.Run.RunID)
	}
	if _, err = c.Conversation(ctx, "missing"); !callosum.IsCode(err, callosum.CodeUnknownConversation) {
		t.Errorf("unknown conversation = %v, want %s", err, callosum.CodeUnknownConversation)
	}
	e.wantModelRequests(2)
}

func TestPublicClientFindsTheHostOfAWorktreeConversation(t *testing.T) {
	ctx := testCtx(t)
	e := newPublicEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Done.")
	})
	codingRepo(t, e.workspace)
	rt := e.runtime(runtime.Seams{})
	if _, err := rt.CreateProject(ctx, "project"); err != nil {
		t.Fatal(err)
	}
	e.serve(rt)
	other := *e
	other.workspace, _ = filepath.EvalSymlinks(t.TempDir())
	other.path, _ = client.SocketPath(e.dataDir, other.workspace)
	other.serve(other.runtime(runtime.Seams{}))

	hosts, err := callosum.Discover(ctx, e.dataDir)
	found := make([]string, 0, len(hosts))
	for _, h := range hosts {
		found = append(found, h.Workspace)
	}
	if err != nil || len(found) != 2 || !slices.Contains(found, e.workspace) || !slices.Contains(found, other.workspace) {
		t.Fatalf("Discover = %v, %v; want both workspaces", found, err)
	}

	c := e.open(ctx, callosum.Options{})
	started := publicStart(ctx, t, c, callosum.StartRequest{RequestID: "req-tree", Prompt: "work", Worktree: true})
	var s screen
	if err = s.follow(ctx, c, started.Run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	if started.Run.Workspace == e.workspace || started.Run.Workspace == "" {
		t.Fatalf("run workspace = %q, want a new worktree", started.Run.Workspace)
	}
	owner, err := callosum.OpenConversation(ctx, e.dataDir, started.Run.ConversationID)
	if err != nil {
		t.Fatalf("OpenConversation: %v", err)
	}
	defer owner.Close()
	if owner.Host().Workspace != e.workspace {
		t.Errorf("owner = %s, want %s", owner.Host().Workspace, e.workspace)
	}
	next := publicStart(ctx, t, owner, callosum.StartRequest{RequestID: "req-tree-2", Prompt: "more", ConversationID: started.Run.ConversationID})
	if next.Run.Workspace != started.Run.Workspace {
		t.Errorf("continued in %s, want %s", next.Run.Workspace, started.Run.Workspace)
	}
	if err = s.follow(ctx, owner, next.Run.RunID, callosum.Latest(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err = callosum.OpenConversation(ctx, e.dataDir, "missing"); !errors.Is(err, callosum.ErrUnavailable) {
		t.Errorf("OpenConversation of an unknown one = %v, want ErrUnavailable", err)
	}
	if _, err = callosum.Open(ctx, callosum.Options{Workspace: other.workspace, Socket: e.path}); !errors.Is(err, callosum.ErrWrongHost) {
		t.Errorf("Open on another workspace's socket = %v, want ErrWrongHost", err)
	}
	if _, err = callosum.Open(ctx, callosum.Options{Workspace: t.TempDir(), DataDir: e.dataDir}); !errors.Is(err, callosum.ErrUnavailable) {
		t.Errorf("Open without a host = %v, want ErrUnavailable", err)
	}
}

func TestPublicClientFindsTheSameDataDirectoryAsTheCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, override := range []string{"", filepath.Join(home, "elsewhere")} {
		t.Setenv("CALLOSUM_HOME", override)
		if got, err := callosum.DefaultDataDir(); err != nil || got != runtime.DefaultDataDir(override, home) {
			t.Errorf("DefaultDataDir with CALLOSUM_HOME=%q = %q, %v", override, got, err)
		}
	}
}

func TestExternalModuleStreamsAReplyWithoutTheRuntime(t *testing.T) {
	ctx := testCtx(t)
	example, err := filepath.Abs("../../examples/external-client")
	if err != nil {
		t.Fatal(err)
	}
	goCommand := func(args ...string) string {
		cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // G204: fixed Go arguments and test-owned output.
		cmd.Dir = example
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			t.Fatalf("go %v: %v\n%s", args, runErr, out)
		}
		return string(out)
	}
	exe := filepath.Join(t.TempDir(), "external-client")
	goCommand("build", "-o", exe, ".")
	const module = "github.com/cheetahbyte/project-callosum/"
	allowed := []string{"example.com/external-client", module + "client", module + "internal/hosted/transport", module + "internal/hosted/wire"}
	for dep := range strings.Lines(goCommand("list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".")) {
		if dep = strings.TrimSpace(dep); dep != "" && !slices.Contains(allowed, dep) {
			t.Errorf("an external caller links %s", dep)
		}
	}

	e := newPublicEnv(t, func(n int, s *somaSession) {
		s.start()
		switch n {
		case 0:
			s.answer("Hello outside.")
		case 1:
			s.toolCall("ask", "ask_user", askWhichDay)
		default:
			s.answer("Friday it is.")
		}
	})
	e.serve(e.runtime(runtime.Seams{}))
	run := func(args ...string) string {
		cmd := exec.CommandContext(ctx, exe, append([]string{"-workspace", e.workspace}, args...)...) //nolint:gosec // G204: the binary built above.
		cmd.Env = append(os.Environ(), "CALLOSUM_HOME="+e.dataDir)
		cmd.Stdin = strings.NewReader("fri\n")
		var out, diag bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diag
		if runErr := cmd.Run(); runErr != nil {
			t.Fatalf("external client %v: %v\n%s", args, runErr, &diag)
		}
		return out.String()
	}
	for range 2 {
		if got := run("-request-id", "req-external", "say hello"); got != "Hello outside." {
			t.Errorf("reply = %q", got)
		}
	}
	if got := run("-list"); !strings.Contains(got, "\tcompleted\tsay hello\n") {
		t.Errorf("list = %q, want the conversation", got)
	}
	if got := run("-ask", "plan"); got != "Friday it is." {
		t.Errorf("reply after a question = %q", got)
	}
	e.wantModelRequests(3)
}
