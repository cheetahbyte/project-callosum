//go:build darwin || linux

// Acceptance tests for a durable host: a real host serving the shared
// runtime.Runtime over its Unix socket, with a real work history in a temp
// data directory and workspace, a loopback Soma fixture behind it, and real
// clients in front of it. Steps are gated by channels, never by sleeps.
package hosted_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cheetahbyte/soma/pkg/soma"

	"github.com/cheetahbyte/project-callosum/internal/hosted"
	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// durableEnv is what durable hosts and runtimes share: a scripted Soma, a
// data directory, a workspace and a socket path. Hosts and runtimes made
// from it see the same history, as a restarted host or another process
// would.
type durableEnv struct {
	t                        *testing.T
	f                        *somaFixture
	path, dataDir, workspace string
}

// newDurableEnv scripts the n-th model request (from 0) with step.
func newDurableEnv(t *testing.T, step func(n int, s *somaSession)) *durableEnv {
	t.Helper()
	var n atomic.Int32
	f := newSoma(t, func(s *somaSession) { step(int(n.Add(1))-1, s) })
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &durableEnv{
		t: t, f: f, path: filepath.Join(shortDir(t), "h.sock"),
		dataDir: filepath.Join(t.TempDir(), "data"), workspace: workspace,
	}
}

// runtime returns a new Runtime of the environment. Each has its own
// history handles and locks, as a separate process does.
func (e *durableEnv) runtime(seams runtime.Seams) *runtime.Runtime {
	env := map[string]string{"SOMA_URL": e.f.srv.URL, "SOMA_TOKEN": somaToken, "SOMA_UPSTREAM": "scripted", "SOMA_MODEL": "test-model"}
	return runtime.New(runtime.Options{
		DataDir: e.dataDir, Workspace: e.workspace, Seams: seams,
		Environment: func(key string) string { return env[key] },
	})
}

func (e *durableEnv) serve(rt *runtime.Runtime) *testHost {
	return serveHost(e.t, e.path, hosted.Options{Runtime: rt})
}

func (e *durableEnv) wantModelRequests(want int) {
	e.t.Helper()
	if posts, _ := e.f.counts(); posts != want {
		e.t.Errorf("Soma saw %d model requests, want %d", posts, want)
	}
}

// secrets are values no frame, snapshot or response may contain.
func (e *durableEnv) secrets(extra ...string) []string {
	return append([]string{somaToken, e.f.srv.URL, strings.TrimPrefix(e.f.srv.URL, "http://")}, extra...)
}

// raw writes one line of a stream response as is.
func (s *somaSession) raw(line string) {
	_, _ = io.WriteString(s.w, line+"\n") // a failed write means the client went away
	_ = http.NewResponseController(s.w).Flush()
}

// toolCall completes the response with a request for one tool call.
func (s *somaSession) toolCall(id, name, args string) {
	s.raw(fmt.Sprintf(`{"done":true,"message":{"role":"assistant","blocks":[{"type":"tool_call","callId":%q,"name":%q,"args":%s}],"stopReason":"tool_calls"}}`, id, name, args))
}

// answer streams text and completes with it.
func (s *somaSession) answer(text string) {
	s.text(text)
	s.done(text, soma.StopEnd, nil)
}

// rawStatus returns the status of a POST to the host at sock.
func rawStatus(ctx context.Context, t *testing.T, sock, path string, body []byte) int {
	t.Helper()
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}}}
	defer hc.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://host"+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// collectAll observes a run to its end from one position and returns
// every frame.
func collectAll(ctx context.Context, t *testing.T, c *client.Client, runID string, from client.Position) []wire.Frame {
	t.Helper()
	var frames []wire.Frame
	if err := c.Observe(ctx, runID, from, func(f wire.Frame) error {
		frames = append(frames, f)
		return nil
	}); err != nil {
		t.Fatalf("Observe: %v", err)
	}
	return frames
}

// operations returns the tools of rec's operations, in order.
func operations(rec runtime.RunRecord) []string {
	var out []string
	for _, e := range rec.Entries {
		if op := e.Operation; op != nil {
			out = append(out, op.Tool)
		}
	}
	return out
}

func TestDurableToolRunOutlivesItsStarter(t *testing.T) {
	ctx := testCtx(t)
	parts := []string{"The note ", "is ", "written."}
	answer := strings.Join(parts, "")
	const prompt = "prompt-sentinel: write the note"
	const content = "tool-content-sentinel\n"
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		switch n {
		case 0:
			s.start()
			if s.wait(gate) {
				s.toolCall("w1", "write", fmt.Sprintf(`{"path":"note","content":%q}`, content))
			}
		case 1:
			scripted(parts, gate)(s)
		default:
			t.Errorf("unexpected model request %d", n)
		}
	})
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	a, b, c := client.New(e.path), client.New(e.path), client.New(e.path)

	// A starts the run, watches its tool call and the first fragment, then leaves.
	run := start(ctx, t, a, "req-tool", prompt)
	if run.ConversationID == "" || run.Saved || run.NotOwned {
		t.Fatalf("started = %s, want a held run with its conversation", dump(run))
	}
	oa := observe(ctx, t, a, run.RunID, client.Latest(), isText(parts[0])).connected(ctx)
	release(ctx, t, gate) // the tool call
	release(ctx, t, gate) // the first fragment
	framesA, err := oa.end(ctx)
	if !errors.Is(err, errStop) {
		t.Fatalf("A's Observe = %v, want the deliberate disconnect", err)
	}
	seenA := fold(t, client.View{}, framesA)
	lastA := framesA[len(framesA)-1].Cursor
	var tools []wire.Tool
	for _, f := range framesA {
		if f.Event != nil && f.Event.Kind == wire.EventTool {
			tools = append(tools, *f.Event.Tool)
		}
	}
	if len(tools) == 0 || tools[0].Name != "write" || tools[len(tools)-1].Phase != "finished" || tools[len(tools)-1].OperationID == "" {
		t.Errorf("tool events = %s, want the write from start to finish", dump(tools))
	}

	// C joins while nobody watches and catches up from a snapshot.
	oc := observe(ctx, t, c, run.RunID, client.Latest(), nil)
	first := oc.next(ctx)
	if s := first.Snapshot; s == nil || s.RunID != run.RunID || s.ConversationID != run.ConversationID || s.Status != wire.StatusActive || s.Text != parts[0] || s.Saved {
		t.Fatalf("C's first frame = %s, want an active snapshot with %q", dump(first), parts[0])
	}
	release(ctx, t, gate)
	oc.untilText(ctx, parts[1])

	// B resumes after A's last cursor and gets exactly the missing events.
	ob := observe(ctx, t, b, run.RunID, client.After(lastA), nil)
	if f := ob.next(ctx); f.Event == nil || f.Cursor != lastA+1 {
		t.Fatalf("B's first frame = %s, want the event at cursor %d", dump(f), lastA+1)
	}
	release(ctx, t, gate)
	release(ctx, t, gate)
	framesB, errB := ob.end(ctx)
	framesC, errC := oc.end(ctx)
	if errB != nil || errC != nil {
		t.Fatalf("Observe: B %v, C %v", errB, errC)
	}
	for _, f := range framesB {
		if f.Snapshot != nil {
			t.Fatalf("B got a snapshot while its events were retained: %s", dump(f))
		}
	}
	if got, want := dump(eventsAfter(framesB, first.Cursor)), dump(eventsAfter(framesC, first.Cursor)); got != want {
		t.Errorf("B and C disagree after cursor %d:\n%s\n%s", first.Cursor, got, want)
	}
	wantEnded(t, fold(t, seenA, framesB), run.RunID, answer, "completed")
	wantEnded(t, fold(t, client.View{}, framesC), run.RunID, answer, "completed")
	e.wantModelRequests(2)

	rec, err := rt.RunRecord(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.RunID != run.RunID || rec.ConversationID != run.ConversationID || rec.Outcome != "completed" || rec.ClientRequest != "req-tool" {
		t.Errorf("record = run %s of %s, outcome %q, request %q", rec.RunID, rec.ConversationID, rec.Outcome, rec.ClientRequest)
	}
	if ops := operations(rec); len(ops) != 1 || ops[0] != "write" {
		t.Errorf("operations = %v, want the write", ops)
	}
	if got, readErr := os.ReadFile(filepath.Join(e.workspace, "note")); readErr != nil || string(got) != content {
		t.Errorf("note = %q, %v", got, readErr)
	}
	snap, err := c.Snapshot(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	wantNoSecrets(t, map[string]string{
		"start": dump(run), "A": dump(framesA), "B": dump(framesB), "C": dump(framesC), "snapshot": dump(snap),
	}, e.secrets(prompt, strings.TrimSpace(content))...)
}

func TestDurableRunCancelledByAnotherClient(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		if n > 0 {
			t.Errorf("unexpected model request %d", n)
			return
		}
		s.start()
		if s.wait(gate) {
			s.text("partial ")
			s.awaitAbort()
		}
	})
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	a, b := client.New(e.path), client.New(e.path)

	run := start(ctx, t, a, "req-cancel", "work until stopped")
	oa := observe(ctx, t, a, run.RunID, client.Latest(), nil).connected(ctx)
	ob := observe(ctx, t, b, run.RunID, client.Latest(), nil).connected(ctx)
	release(ctx, t, gate)
	oa.untilText(ctx, "partial ")
	ob.untilText(ctx, "partial ")

	snap, err := b.Cancel(ctx, run.RunID)
	if err != nil || (snap.Status != wire.StatusStopping && snap.Status != wire.StatusEnded) {
		t.Fatalf("cancel = %s, %v; want stopping or ended", dump(snap), err)
	}
	framesA, errA := oa.end(ctx)
	framesB, errB := ob.end(ctx)
	if errA != nil || errB != nil {
		t.Fatalf("Observe: A %v, B %v", errA, errB)
	}
	wantEnded(t, fold(t, client.View{}, framesA), run.RunID, "partial ", "cancelled")
	wantEnded(t, fold(t, client.View{}, framesB), run.RunID, "partial ", "cancelled")
	if again, cancelErr := a.Cancel(ctx, run.RunID); cancelErr != nil || again.Status != wire.StatusEnded || again.Result.Outcome != "cancelled" {
		t.Errorf("second cancel = %s, %v", dump(again), cancelErr)
	}
	rec, err := rt.RunRecord(ctx, run.RunID)
	if err != nil || rec.Outcome != "cancelled" || !rec.CancelAccepted || rec.Live {
		t.Errorf("record: outcome %q, cancel accepted %v, live %v, %v", rec.Outcome, rec.CancelAccepted, rec.Live, err)
	}
	e.wantModelRequests(1)
}

func TestDurableRunsAreReportedFromHistoryAfterARestart(t *testing.T) {
	ctx := testCtx(t)
	const prompt = "prompt-sentinel: say the saved answer"
	const answer = "Saved answer."
	e := newDurableEnv(t, func(n int, s *somaSession) {
		if n > 0 {
			t.Errorf("unexpected model request %d", n)
			return
		}
		s.start()
		s.answer(answer)
	})
	first := e.serve(e.runtime(runtime.Seams{}))
	a := client.New(e.path)
	before, err := a.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := start(ctx, t, a, "req-restart", prompt)
	view, err := a.Follow(ctx, run.RunID, client.Latest(), func(wire.Frame) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, view, run.RunID, answer, "completed")
	if err = first.stop(); err != nil {
		t.Fatal(err)
	}

	// A new host on the same socket, data directory and workspace.
	e.serve(e.runtime(runtime.Seams{}))
	c := client.New(e.path)
	after, err := c.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.InstanceID == before.InstanceID || after.InstanceID == "" || !after.Durable || after.Workspace != e.workspace ||
		after.PID != os.Getpid() || after.StartedAt.Before(before.StartedAt) {
		t.Errorf("host after restart = %s, before = %s", dump(after), dump(before))
	}

	snap, err := c.Snapshot(ctx, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if snap.RunID != run.RunID || snap.ConversationID != run.ConversationID || !snap.Saved || snap.NotOwned || snap.Cursor != 0 ||
		snap.Status != wire.StatusEnded || snap.Text != answer || snap.Result == nil || snap.Result.Outcome != "completed" {
		t.Fatalf("snapshot after restart = %s, want the saved ended run", dump(snap))
	}
	for _, from := range []client.Position{client.Latest(), client.After(0), client.After(view.Cursor)} {
		frames := collectAll(ctx, t, c, run.RunID, from)
		if len(frames) != 1 || frames[0].Snapshot == nil || dump(*frames[0].Snapshot) != dump(snap) {
			t.Errorf("events from %+v = %s, want the saved snapshot alone", from, dump(frames))
		}
	}

	dup, err := c.Start(ctx, wire.StartRequest{RequestID: "req-restart", Prompt: prompt})
	if err != nil || !dup.Duplicate || dump(dup.Run) != dump(snap) {
		t.Errorf("resend = %s, %v; want a duplicate of the saved run", dump(dup), err)
	}
	if status := rawStatus(ctx, t, e.path, "/v1/runs", []byte(`{"request_id":"req-restart","prompt":"`+prompt+`"}`)); status != http.StatusOK {
		t.Errorf("resend status = %d, want 200", status)
	}
	if _, err := c.Start(ctx, wire.StartRequest{RequestID: "req-restart", Prompt: "another prompt"}); !client.IsCode(err, wire.CodeRequestConflict) {
		t.Errorf("resend with another prompt = %v, want %s", err, wire.CodeRequestConflict)
	}
	if cancelled, err := c.Cancel(ctx, run.RunID); err != nil || dump(cancelled) != dump(snap) {
		t.Errorf("cancel of the saved run = %s, %v; want it unchanged", dump(cancelled), err)
	}
	if _, err := c.Snapshot(ctx, "no-such-run"); !client.IsCode(err, wire.CodeUnknownRun) {
		t.Errorf("snapshot of an unknown run = %v, want %s", err, wire.CodeUnknownRun)
	}
	e.wantModelRequests(1)
	wantNoSecrets(t, map[string]string{
		"snapshot":     dump(snap),
		"duplicate":    dump(dup),
		"host":         dump(after),
		"raw snapshot": string(rawGet(ctx, t, e.path, "/v1/runs/"+run.RunID)),
		"raw events":   string(rawGet(ctx, t, e.path, "/v1/runs/"+run.RunID+"/events?after=0")),
	}, e.secrets(prompt)...)
}

// crashed is the value a barrier panics with to leave a run dead.
type crashed struct{}

func TestDeadRunsAreReportedInterruptedAndNeverResumed(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n < 2 {
			s.toolCall(fmt.Sprintf("l%d", n), "list", `{"path":"."}`)
		} else {
			s.answer("handoff complete")
		}
	})
	// crash runs an agent run in another Runtime that dies once it recorded
	// its tool call's intent, as a killed process would.
	crash := func() string {
		t.Helper()
		rt := e.runtime(runtime.Seams{Barrier: func(name string) {
			if name == "after-intent" {
				panic(crashed{})
			}
		}})
		accepted := make(chan string, 1)
		func() {
			defer func() {
				if r := recover(); r != (crashed{}) {
					t.Fatalf("recovered %v, want the barrier's crash", r)
				}
			}()
			_, err := rt.Run(ctx, runtime.Request{Prompt: "list the files"}, func(ev runtime.Event) {
				if ev.Kind == runtime.EventAccepted {
					accepted <- ev.RunID
				}
			})
			t.Fatalf("run returned %v instead of crashing", err)
		}()
		return <-accepted
	}

	// One run dies before the host starts, and is recovered as it starts.
	beforeStart := crash()
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	if rec, err := rt.RunRecord(ctx, beforeStart); err != nil || rec.Recovery == nil || rec.Recovery.Disposition != "interrupted" {
		t.Fatalf("run dead before the host started: recovery %+v, %v", rec.Recovery, err)
	}
	// Another dies while the host serves, and is recovered when first asked for.
	whileServing := crash()
	if rec, err := rt.RunRecord(ctx, whileServing); err != nil || rec.Recovery != nil || rec.Outcome != "" || rec.Live {
		t.Fatalf("run dead while serving: recovery %+v, outcome %q, live %v, %v", rec.Recovery, rec.Outcome, rec.Live, err)
	}

	c := client.New(e.path)
	for _, id := range []string{beforeStart, whileServing} {
		snap, err := c.Snapshot(ctx, id)
		if err != nil || snap.RunID != id || !snap.Saved || snap.NotOwned || snap.Status != wire.StatusEnded ||
			snap.Result == nil || snap.Result.Outcome != "interrupted" || snap.ConversationID == "" {
			t.Errorf("snapshot of dead run %s = %s, %v; want ended interrupted", id, dump(snap), err)
		}
		if frames := collectAll(ctx, t, c, id, client.Latest()); len(frames) != 1 || frames[0].Snapshot == nil || dump(*frames[0].Snapshot) != dump(snap) {
			t.Errorf("events of dead run %s = %s, want its snapshot alone", id, dump(frames))
		}
		if cancelled, err := c.Cancel(ctx, id); err != nil || dump(cancelled) != dump(snap) {
			t.Errorf("cancel of dead run %s = %s, %v; want it unchanged", id, dump(cancelled), err)
		}
	}
	if rec, err := rt.RunRecord(ctx, whileServing); err != nil || rec.Recovery == nil || rec.Recovery.Disposition != "interrupted" || rec.Outcome != "" {
		t.Errorf("run dead while serving after the host reported it: recovery %+v, outcome %q, %v", rec.Recovery, rec.Outcome, err)
	}
	e.wantModelRequests(2) // one per dead run; neither was resumed or retried

	src, err := c.Snapshot(ctx, beforeStart)
	if err != nil {
		t.Fatal(err)
	}
	start := wire.StartRequest{RequestID: "handoff", HandoffOf: src.ConversationID, Prompt: "continue elsewhere"}
	first, err := c.Start(ctx, start)
	if err != nil || first.Duplicate || first.Run.HandoffOf != src.ConversationID {
		t.Fatalf("handoff = %s, %v", dump(first), err)
	}
	collectAll(ctx, t, c, first.Run.RunID, client.After(0))
	snapshot, err := c.Snapshot(ctx, first.Run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	var recovered []string
	for _, d := range snapshot.Diagnostics {
		if d.Kind == string(runtime.EventRecovered) {
			recovered = append(recovered, d.RunID)
		}
	}
	if len(recovered) != 1 || recovered[0] != beforeStart {
		t.Errorf("startup recovery notices = %v, want [%s]", recovered, beforeStart)
	}
	start.HandoffOf = start.HandoffOf[:8]
	retry, err := c.Start(ctx, start)
	if err != nil || !retry.Duplicate || retry.Run.RunID != first.Run.RunID {
		t.Errorf("handoff retry = %s, %v; want duplicate of %s", dump(retry), err, first.Run.RunID)
	}
	e.wantModelRequests(3)
}

func TestRunLiveInAnotherProcessIsNotTakenOver(t *testing.T) {
	ctx := testCtx(t)
	gate := make(chan struct{})
	e := newDurableEnv(t, func(n int, s *somaSession) {
		if n > 0 {
			t.Errorf("unexpected model request %d", n)
			return
		}
		s.start()
		if s.wait(gate) {
			s.answer("done elsewhere")
		}
	})
	e.serve(e.runtime(runtime.Seams{}))

	// Another owner, with its own Runtime, works in the workspace.
	other := e.runtime(runtime.Seams{})
	accepted := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		res, err := other.Run(ctx, runtime.Request{Prompt: "work elsewhere", RequestID: "req-elsewhere"}, func(ev runtime.Event) {
			if ev.Kind == runtime.EventAccepted {
				accepted <- ev.RunID
			}
		})
		if err == nil && (res.Text != "done elsewhere" || res.Outcome != "completed") {
			err = fmt.Errorf("result %+v", res)
		}
		done <- err
	}()
	liveRun := receive(ctx, t, accepted)
	receive(ctx, t, e.f.dispatched) // its model request is in flight

	c := client.New(e.path)
	snap, err := c.Snapshot(ctx, liveRun)
	if err != nil || snap.RunID != liveRun || !snap.NotOwned || snap.Status != wire.StatusActive || snap.ConversationID == "" || snap.Result != nil {
		t.Fatalf("snapshot of the other owner's run = %s, %v; want it active and not owned", dump(snap), err)
	}
	if err = c.Observe(ctx, liveRun, client.Latest(), func(f wire.Frame) error {
		t.Errorf("frame of a run not owned: %s", dump(f))
		return nil
	}); !client.IsCode(err, wire.CodeNotOwner) {
		t.Errorf("Observe = %v, want %s", err, wire.CodeNotOwner)
	}
	if _, err = c.Cancel(ctx, liveRun); !client.IsCode(err, wire.CodeNotOwner) {
		t.Errorf("Cancel = %v, want %s", err, wire.CodeNotOwner)
	}
	dup, err := c.Start(ctx, wire.StartRequest{RequestID: "req-elsewhere", Prompt: "work elsewhere"})
	if err != nil || !dup.Duplicate || dup.Run.RunID != liveRun || !dup.Run.NotOwned {
		t.Errorf("resend of the other owner's request = %s, %v; want a duplicate not owned", dump(dup), err)
	}
	if _, err = c.Start(ctx, wire.StartRequest{RequestID: "req-new", Prompt: "another task"}); !client.IsCode(err, wire.CodeBusy) {
		t.Errorf("start while the workspace is busy = %v, want %s", err, wire.CodeBusy)
	}
	e.wantModelRequests(1)

	release(ctx, t, gate)
	if err = receive(ctx, t, done); err != nil {
		t.Fatalf("the other owner's run: %v", err)
	}
	ended, err := c.Snapshot(ctx, liveRun)
	if err != nil || ended.NotOwned || ended.Status != wire.StatusEnded || ended.Text != "done elsewhere" || ended.Result.Outcome != "completed" {
		t.Errorf("snapshot after the owner finished = %s, %v", dump(ended), err)
	}
	e.wantModelRequests(1)
}

func TestStartNamingAnotherWorkspaceIsRefused(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("here")
	})
	rt := e.runtime(runtime.Seams{})
	e.serve(rt)
	c := client.New(e.path)
	if info, err := c.Host(ctx); err != nil || !info.Durable || info.Workspace != e.workspace || info.PID != os.Getpid() {
		t.Errorf("host = %s, %v", dump(info), err)
	}

	if _, err := c.Start(ctx, wire.StartRequest{RequestID: "req-elsewhere", Prompt: "hi", Workspace: t.TempDir()}); !client.IsCode(err, wire.CodeWorkspaceMismatch) {
		t.Errorf("start in another workspace = %v, want %s", err, wire.CodeWorkspaceMismatch)
	}
	if _, err := c.Start(ctx, wire.StartRequest{RequestID: "req-relative", Prompt: "hi", Workspace: "relative/dir"}); !client.IsCode(err, wire.CodeInvalidRequest) {
		t.Errorf("start in a relative workspace = %v, want %s", err, wire.CodeInvalidRequest)
	}
	e.wantModelRequests(0)
	if convs, err := rt.Conversations(ctx); err != nil || len(convs) != 0 {
		t.Errorf("conversations after refusals = %+v, %v; want none", convs, err)
	}

	// A symlinked spelling names the same workspace.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(e.workspace, link); err != nil {
		t.Fatal(err)
	}
	resp, err := c.Start(ctx, wire.StartRequest{RequestID: "req-here", Prompt: "hi", Workspace: link})
	if err != nil || resp.Duplicate {
		t.Fatalf("start in the host's workspace = %s, %v", dump(resp), err)
	}
	view, err := c.Follow(ctx, resp.Run.RunID, client.Latest(), func(wire.Frame) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, view, resp.Run.RunID, "here", "completed")
	if view.ConversationID != resp.Run.ConversationID || view.ConversationID == "" {
		t.Errorf("view conversation = %q, want %q", view.ConversationID, resp.Run.ConversationID)
	}
}

func TestInMemoryHostServesNoWorkspace(t *testing.T) {
	ctx := testCtx(t)
	path, f, _ := setup(t, hosted.Options{}, []string{"unused"})
	c := client.New(path)
	if info, err := c.Host(ctx); err != nil || info.Durable || info.Workspace != "" || info.InstanceID == "" || info.PID != os.Getpid() {
		t.Errorf("host = %s, %v", dump(info), err)
	}
	if _, err := c.Start(ctx, wire.StartRequest{RequestID: "req-ws", Prompt: "hi", Workspace: t.TempDir()}); !client.IsCode(err, wire.CodeWorkspaceMismatch) {
		t.Errorf("start naming a workspace = %v, want %s", err, wire.CodeWorkspaceMismatch)
	}
	if posts, _ := f.counts(); posts != 0 {
		t.Errorf("Soma saw %d requests, want 0", posts)
	}
}

func TestListenChecksTheDurableRuntime(t *testing.T) {
	e := newDurableEnv(t, func(int, *somaSession) { t.Error("unexpected model request") })
	for name, opts := range map[string]hosted.Options{
		"run and runtime":   {Run: hosted.Inference(e.f.config()), Runtime: e.runtime(runtime.Seams{})},
		"relative space":    {Runtime: runtime.New(runtime.Options{DataDir: e.dataDir, Workspace: "relative"})},
		"no data directory": {Runtime: runtime.New(runtime.Options{Workspace: e.workspace})},
	} {
		opts.SocketPath = e.path
		if h, err := hosted.Listen(opts); err == nil {
			_ = h.Close()
			t.Errorf("%s: Listen succeeded", name)
		}
		if _, err := os.Stat(e.path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the socket exists after a refused Listen: %v", name, err)
		}
	}
}
