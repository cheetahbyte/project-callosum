package runtime_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// These tests drive the lifecycle of runs through the Runtime API only:
// every path is explicit, runs are gated with channels inside the fake
// gateway or a tool call, and outcomes are read back through the API.

// lifeHold is the prompt the gated step holds inside the gateway.
const lifeHold = "hold this run"

// lifeGate holds a request inside the gateway until it is opened.
type lifeGate struct {
	entered chan struct{} // closed when the held request arrived
	release chan struct{} // closed to answer it
	enter   sync.Once
	open    sync.Once
}

func lifeNewGate() *lifeGate {
	return &lifeGate{entered: make(chan struct{}), release: make(chan struct{})}
}

// hold marks the request as arrived and blocks until the gate opens.
func (g *lifeGate) hold() {
	g.enter.Do(func() { close(g.entered) })
	<-g.release
}

func (g *lifeGate) openGate() { g.open.Do(func() { close(g.release) }) }

// lifeStep answers a request: it holds a request whose last message is
// lifeHold and then answers "held done", and answers every other request
// with "answer to <last message>".
func lifeStep(g *lifeGate) func(int, wire.Request) string {
	return func(_ int, req wire.Request) string {
		last := lastText(req)
		if last == lifeHold {
			g.hold()
			return answer("held done")
		}
		return answer("answer to " + last)
	}
}

// lifeContains reports whether text appears anywhere in req.
func lifeContains(req wire.Request, text string) bool {
	all, err := json.Marshal(req)
	if err != nil {
		return false
	}
	needle, err := json.Marshal(text)
	if err != nil {
		return false
	}
	return strings.Contains(string(all), strings.Trim(string(needle), `"`))
}

// lifeRun is a run working in the background.
type lifeRun struct {
	done chan struct{}
	seen events
	res  inference.Result
	err  error
}

// lifeStart starts req on rt and waits until g holds its request. The
// gate is opened and the run awaited at cleanup, so a failing test cannot
// hang. Register it after the gateway, so it runs before the gateway closes.
// A passing test finishes the run itself: the run's context derives from
// t.Context, which is cancelled before cleanup.
func lifeStart(t *testing.T, rt *runtime.Runtime, req runtime.Request, g *lifeGate) *lifeRun {
	t.Helper()
	ctx := deadline(t)
	r := &lifeRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.res, r.err = rt.Run(ctx, req, r.seen.observe)
	}()
	t.Cleanup(func() {
		g.openGate()
		<-r.done
	})
	select {
	case <-g.entered:
	case <-r.done:
		t.Fatalf("run ended before the gateway held it: %+v, %v", r.res, r.err)
	case <-ctx.Done():
		t.Fatal("the gateway never held the run")
	}
	return r
}

// finish opens the gate and returns the run's result.
func (r *lifeRun) finish(t *testing.T, g *lifeGate) (inference.Result, error) {
	t.Helper()
	g.openGate()
	<-r.done
	return r.res, r.err
}

// lifeRefusal returns err as a refusal with reason, or fails.
func lifeRefusal(t *testing.T, err error, reason runtime.RefusalReason) *runtime.RefusalError {
	t.Helper()
	refusal, ok := errors.AsType[*runtime.RefusalError](err)
	if !ok {
		t.Fatalf("error = %v, want a refusal (%s)", err, reason)
	}
	if refusal.Reason != reason {
		t.Fatalf("refusal reason = %s, want %s (%v)", refusal.Reason, reason, err)
	}
	return refusal
}

// lifeInputError checks that err is an input error for field.
func lifeInputError(t *testing.T, err error, field string) {
	t.Helper()
	ie, ok := errors.AsType[*inference.InputError](err)
	if !ok || ie.Field != field {
		t.Errorf("error = %v (%T), want an input error for %q", err, err, field)
	}
}

// lifeComplete runs req to completion and returns its result and the
// accepted turn.
func lifeComplete(t *testing.T, rt *runtime.Runtime, req runtime.Request) (inference.Result, runtime.Accepted) {
	t.Helper()
	var seen events
	res, err := rt.Run(deadline(t), req, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", res, err)
	}
	return res, seen.accepted(t)
}

// lifeIn returns the path of name inside dir, refusing any other path.
func lifeIn(t *testing.T, dir, name string) string {
	t.Helper()
	if !filepath.IsLocal(name) {
		t.Fatalf("%q is not a local name", name)
	}
	return filepath.Join(dir, name)
}

func lifeNoGateway(t *testing.T) *scripted {
	t.Helper()
	return newScripted(t, func(int, wire.Request) string {
		t.Error("the gateway received a request")
		return "error:unexpected"
	})
}

func TestLifeCancelWhileToolRunsRecordsCancellation(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	seams := runtime.Seams{WrapCall: func(next runtime.ToolCall) runtime.ToolCall {
		return func(ctx context.Context, name string, args json.RawMessage) (string, error) {
			res, err := next(ctx, name, args)
			if name != "write" || err != nil {
				return res, err
			}
			// The write happened; ask to stop and block until the run stops.
			once.Do(func() { close(started) })
			<-ctx.Done()
			return "", ctx.Err()
		}
	}}
	rt, workspace, _ := host(t, seams)
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("w1", "write", `{"path":"note","content":"hello\n"}`))
		}
		t.Error("request after cancellation")
		return answer("no")
	})
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()
	var seen events
	res, err := rt.Run(ctx, runtime.Request{Prompt: "write a note", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCancelled {
		t.Fatalf("run: %+v, %v", res, err)
	}
	if got, readErr := os.ReadFile(lifeIn(t, workspace, "note")); readErr != nil || string(got) != "hello\n" {
		t.Errorf("note = %q, %v", got, readErr)
	}
	rec, err := rt.RunRecord(t.Context(), res.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !rec.CancelAccepted || rec.Outcome != "cancelled" || rec.Live {
		t.Errorf("record: cancel accepted %v, outcome %q, live %v", rec.CancelAccepted, rec.Outcome, rec.Live)
	}
	var ops []string
	for _, e := range rec.Entries {
		if op := e.Operation; op != nil {
			ops = append(ops, op.Tool+":"+op.Outcome+":"+op.Effect)
		}
	}
	if len(ops) != 1 || ops[0] != "write:cancelled:unknown" {
		t.Errorf("operations = %v, want the write cancelled with unknown effect", ops)
	}
	if len(rec.Calls) != 1 || rec.Calls[0].State != runtime.CallUnknown {
		t.Errorf("calls = %+v, want one call of unknown effect", rec.Calls)
	}
	if len(gateway.requests()) != 1 {
		t.Errorf("requests = %d, want 1", len(gateway.requests()))
	}
}

// lifeCrash is the value the barrier panics with to leave a run dead.
type lifeCrash struct{}

func TestLifeDeadRunIsRecoveredByTheNextRunAndNotResumed(t *testing.T) {
	crashing := runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(lifeCrash{})
		}
	}}
	crashed, workspace, dataDir := host(t, crashing)
	if err := os.WriteFile(filepath.Join(workspace, "note"), []byte("secret content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gateway := newScripted(t, func(n int, _ wire.Request) string {
		if n == 0 {
			return calls(callBlock("r1", "read", `{"path":"note"}`))
		}
		return answer("fresh")
	})
	var dead events
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the barrier's crash", r)
			}
		}()
		_, err := crashed.Run(deadline(t), runtime.Request{Prompt: "read the note", Model: gateway.model()}, dead.observe)
		t.Fatalf("run returned %v instead of crashing", err)
	}()
	deadRun := dead.accepted(t).RunID
	if rec, err := crashed.RunRecord(t.Context(), deadRun); err != nil || rec.Outcome != "" || rec.Live || rec.Recovery != nil {
		t.Fatalf("dead run before recovery: outcome %q live %v recovery %+v, %v", rec.Outcome, rec.Live, rec.Recovery, err)
	}

	fresh := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	var seen events
	res, err := fresh.Run(deadline(t), runtime.Request{Prompt: "next", Model: gateway.model()}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "fresh" {
		t.Fatalf("next run: %+v, %v", res, err)
	}
	recoveredAt, acceptedAt := -1, -1
	seen.mu.Lock()
	for i, ev := range seen.all {
		switch {
		case ev.Kind == runtime.EventRecovered && recoveredAt < 0:
			recoveredAt = i
		case ev.Kind == runtime.EventAccepted && acceptedAt < 0:
			acceptedAt = i
		}
	}
	seen.mu.Unlock()
	if recoveredAt < 0 || acceptedAt < 0 || recoveredAt > acceptedAt {
		t.Fatalf("recovered at %d, accepted at %d: want recovery before acceptance", recoveredAt, acceptedAt)
	}
	recovered := seen.of(runtime.EventRecovered)
	if len(recovered) != 1 || recovered[0].RunID != deadRun {
		t.Fatalf("recovered events = %+v, want one for %s", recovered, deadRun)
	}
	if r := recovered[0].Recovery; r.Disposition != "interrupted" || r.Unknown != 1 || r.Confirmed != 0 || r.NotStarted != 0 {
		t.Errorf("recovery = %+v, want interrupted with one unknown call", r)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 || lastText(reqs[1]) != "next" || lifeContains(reqs[1], "secret content") || lifeContains(reqs[1], "read the note") {
		t.Errorf("requests = %d, want the dead run's one and the next prompt alone", len(reqs))
	}
	rec, err := fresh.RunRecord(t.Context(), deadRun)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Recovery == nil || rec.Recovery.Disposition != "interrupted" || rec.Outcome != "" || rec.Live {
		t.Errorf("dead run after recovery: recovery %+v, outcome %q, live %v", rec.Recovery, rec.Outcome, rec.Live)
	}
}

func TestLifeSteeringReachesTheNextRequestOnce(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	runID := run.seen.accepted(t).RunID

	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	const message = "please also mention the weather"
	receipt, err := client.Steer(t.Context(), runID, message, "steer-1")
	if err != nil || receipt.Duplicate || receipt.ID == "" || receipt.State != "pending" {
		t.Fatalf("steer: %+v, %v", receipt, err)
	}
	again, err := client.Steer(t.Context(), runID, message, "steer-1")
	if err != nil || !again.Duplicate || again.ID != receipt.ID {
		t.Fatalf("resent steer: %+v, %v", again, err)
	}

	res, err := run.finish(t, g)
	if err != nil || res.Outcome != inference.OutcomeCompleted || !strings.HasSuffix(res.Text, message) {
		t.Fatalf("run: %+v, %v; want a completion answering the steering", res, err)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 || lifeContains(reqs[0], message) || !lifeContains(reqs[1], message) {
		t.Fatalf("requests = %d; want the steering in the second request only", len(reqs))
	}
	var delivered []inference.SteeringInfo
	for _, ev := range run.seen.of(runtime.EventProgress) {
		if ev.Progress.Kind == inference.EventSteering && ev.Progress.Steering.Phase == inference.SteeringDelivered {
			delivered = append(delivered, ev.Progress.Steering)
		}
	}
	if len(delivered) != 1 || delivered[0].ID != receipt.ID {
		t.Errorf("steering delivered events = %+v, want one for %s", delivered, receipt.ID)
	}

	if late, lateErr := client.Steer(t.Context(), runID, "too late", "steer-2"); lateErr == nil {
		t.Errorf("steering a finished run was accepted: %+v", late)
	}
	rec, err := rt.RunRecord(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.Steering) != 1 || rec.Steering[0].ID != receipt.ID || rec.Steering[0].State != "delivered" {
		t.Errorf("recorded steering = %+v, want only the delivered message", rec.Steering)
	}
}

func TestLifeMessageToWorkingConversationBecomesFollowUp(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	live := run.seen.accepted(t)

	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	var followSeen events
	res, err := client.Run(deadline(t), runtime.Request{Prompt: "how is it going", Model: gateway.model(), Conversation: live.ConversationID}, followSeen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("follow-up while an agent run holds the workspace: %+v, %v", res, err)
	}
	follow := followSeen.accepted(t)
	if follow.SideKind != runtime.SideFollowUp || follow.SideOf != live.RunID || follow.FollowUpOf != live.ConversationID || follow.ConversationID == live.ConversationID {
		t.Errorf("follow-up accepted = %+v, live run %+v", follow, live)
	}
	if !strings.HasSuffix(res.Text, "how is it going") || !strings.Contains(res.Text, "objective: "+lifeHold) {
		t.Errorf("follow-up was not answered from a snapshot of the live run: %q", res.Text)
	}
	lifeWantTextOnly(t, gateway, client, res.RunID, "how is it going", &followSeen)
	rec, err := client.RunRecord(t.Context(), live.RunID)
	if err != nil || !rec.Live || rec.Outcome != "" || rec.ConversationID != live.ConversationID {
		t.Errorf("live run after follow-up: live %v outcome %q conversation %q, %v", rec.Live, rec.Outcome, rec.ConversationID, err)
	}

	sent := len(gateway.requests())
	limited := gateway.model()
	limited.Budget.MaxRequests = 2
	for name, req := range map[string]runtime.Request{
		"budget": {Prompt: "how is it going", Model: limited, Conversation: live.ConversationID},
		"retain": {Prompt: "how is it going", Model: gateway.model(), Conversation: live.ConversationID, Retain: true},
	} {
		_, refused := client.Run(deadline(t), req, nil)
		refusal := lifeRefusal(t, refused, runtime.RefusedFollowUpOptions)
		if refusal.RunID != live.RunID || refusal.Conversation != live.ConversationID {
			t.Errorf("%s: refusal = %+v", name, refusal)
		}
	}
	if got := len(gateway.requests()); got != sent {
		t.Errorf("requests after refusals = %d, want %d", got, sent)
	}

	if done, doneErr := run.finish(t, g); doneErr != nil || done.Outcome != inference.OutcomeCompleted || done.Text != "held done" {
		t.Errorf("live run: %+v, %v", done, doneErr)
	}
	turns, err := rt.Turns(t.Context(), live.ConversationID)
	if err != nil || len(turns) != 1 || turns[0].Prompt != lifeHold {
		t.Errorf("live conversation turns = %+v, %v", turns, err)
	}
}

func TestLifeSideQuestionNeedsALiveRun(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	live := run.seen.accepted(t)

	client := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	var sideSeen events
	res, err := client.Run(deadline(t), runtime.Request{Prompt: "what time is it", Model: gateway.model(), AskDuring: live.RunID}, sideSeen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("side question while an agent run holds the workspace: %+v, %v", res, err)
	}
	side := sideSeen.accepted(t)
	if side.SideKind != runtime.SideQuestion || side.SideOf != live.RunID || side.ConversationID == live.ConversationID || res.Text != "answer to what time is it" {
		t.Errorf("side question: accepted %+v, result %+v", side, res)
	}
	lifeWantTextOnly(t, gateway, client, res.RunID, "what time is it", &sideSeen)

	if done, doneErr := run.finish(t, g); doneErr != nil || done.Outcome != inference.OutcomeCompleted {
		t.Fatalf("live run: %+v, %v", done, doneErr)
	}
	sent := len(gateway.requests())
	_, err = client.Run(deadline(t), runtime.Request{Prompt: "still there?", Model: gateway.model(), AskDuring: live.RunID}, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedAsk); refusal.RunID != live.RunID {
		t.Errorf("refusal = %+v", refusal)
	}
	if got := len(gateway.requests()); got != sent {
		t.Errorf("requests after refusal = %d, want %d", got, sent)
	}
}

func TestLifeHandoffStartsNewConversationOnlyWhenSettled(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := lifeNewGate()
	gateway := newScripted(t, lifeStep(g))
	const earlier = "the codeword is heron"
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: earlier, Model: gateway.model()})

	_, handoff := lifeComplete(t, rt, runtime.Request{Prompt: "carry on", Model: gateway.model(), HandoffOf: first.ConversationID})
	if handoff.HandoffOf != first.ConversationID || handoff.RecordBytes <= 0 || handoff.ConversationID == first.ConversationID {
		t.Errorf("handoff accepted = %+v", handoff)
	}
	reqs := gateway.requests()
	if len(reqs) != 2 || !lifeContains(reqs[1], earlier) || !strings.HasSuffix(lastText(reqs[1]), "carry on") {
		t.Errorf("handoff request does not carry the earlier prompt (requests %d)", len(reqs))
	}

	run := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, g)
	working := run.seen.accepted(t)
	_, err := rt.Run(deadline(t), runtime.Request{Prompt: "carry on", Model: gateway.model(), HandoffOf: working.ConversationID}, nil)
	if refusal := lifeRefusal(t, err, runtime.RefusedHandoffLive); refusal.RunID != working.RunID || refusal.HandoffOf != working.ConversationID {
		t.Errorf("refusal = %+v", refusal)
	}
	if got := len(gateway.requests()); got != 3 {
		t.Errorf("requests = %d, want 3 (nothing sent for the refused handoff)", got)
	}
	if done, err := run.finish(t, g); err != nil || done.Outcome != inference.OutcomeCompleted {
		t.Errorf("working run: %+v, %v", done, err)
	}
}

func TestLifeResentRequestIDIsRefusedAsDuplicate(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, lifeStep(lifeNewGate()))
	req := runtime.Request{Prompt: "say hi", Model: gateway.model(), RequestID: "client-request-7"}
	res, first := lifeComplete(t, rt, req)

	var seen events
	_, err := rt.Run(deadline(t), req, seen.observe)
	refusal := lifeRefusal(t, err, runtime.RefusedDuplicate)
	if refusal.RunID != res.RunID || refusal.ConversationID != first.ConversationID || refusal.Outcome != "completed" {
		t.Errorf("refusal = %+v, want run %s of %s completed", refusal, res.RunID, first.ConversationID)
	}
	if got := len(gateway.requests()); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
	if got := seen.of(runtime.EventAccepted); len(got) != 0 {
		t.Errorf("a duplicate was accepted: %+v", got)
	}
}

func TestLifeContinuationOverContextLimitIsRefused(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, lifeStep(lifeNewGate()))
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "a first turn with some words", Model: gateway.model()})

	_, err := rt.Run(deadline(t), runtime.Request{Prompt: "go on", Model: gateway.model(), Conversation: first.ConversationID, MaxContextBytes: 16}, nil)
	refusal := lifeRefusal(t, err, runtime.RefusedContext)
	if refusal.Limit == nil || refusal.Limit.Limit != 16 || refusal.Limit.Size <= 16 || refusal.Conversation != first.ConversationID {
		t.Errorf("refusal = %+v, limit %+v", refusal, refusal.Limit)
	}
	if got := len(gateway.requests()); got != 1 {
		t.Errorf("requests = %d, want 1", got)
	}
	turns, err := rt.Turns(t.Context(), first.ConversationID)
	if err != nil || len(turns) != 1 {
		t.Errorf("turns after refusal = %d, %v; want 1", len(turns), err)
	}
}

func TestLifeEphemeralRunSavesNothing(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "note"), []byte("plain words\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(t.TempDir(), "never")
	for name, dir := range map[string]string{"unused data dir": dataDir, "no data dir": ""} {
		gateway := newScripted(t, func(n int, req wire.Request) string {
			if n == 0 {
				return calls(callBlock("r1", "read", `{"path":"note"}`))
			}
			if !strings.Contains(lastText(req), "plain words") {
				t.Errorf("tool result %q lacks the file", lastText(req))
			}
			return answer("read it")
		})
		rt := runtime.New(runtime.Options{DataDir: dir, Workspace: workspace})
		var seen events
		res, err := rt.Run(deadline(t), runtime.Request{Prompt: "read the note", Model: gateway.model(), Ephemeral: true}, seen.observe)
		if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "read it" {
			t.Fatalf("%s: run %+v, %v", name, res, err)
		}
		if got := seen.of(runtime.EventAccepted); len(got) != 0 {
			t.Errorf("%s: an ephemeral run was accepted into history: %+v", name, got)
		}
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("data directory: %v, want it never created", err)
	}
	if entries, err := os.ReadDir(workspace); err != nil || len(entries) != 1 {
		t.Errorf("workspace entries = %d, %v; want only the note", len(entries), err)
	}

	quiet := lifeNoGateway(t)
	rt := runtime.New(runtime.Options{Workspace: workspace})
	base := runtime.Request{Prompt: "p", Model: quiet.model(), Ephemeral: true}
	handoff, budget, badID := base, base, base
	handoff.HandoffOf = "anything"
	budget.Model.Budget.MaxRequests = runtime.MaxRequests + 1
	badID.RequestID = "bad\nid"
	for _, c := range []struct {
		req   runtime.Request
		field string
	}{{handoff, "ephemeral"}, {budget, "budget"}, {badID, "request"}} {
		_, err := rt.Run(deadline(t), c.req, nil)
		lifeInputError(t, err, c.field)
	}
}

func TestLifeDurableRunsNeedExplicitAbsolutePaths(t *testing.T) {
	quiet := lifeNoGateway(t)
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	relative := "life-relative-" + filepath.Base(t.TempDir())
	req := runtime.Request{Prompt: "p", Model: quiet.model()}
	cases := []struct {
		name string
		opt  runtime.Options
		want error
	}{
		{"no data dir", runtime.Options{Workspace: workspace}, runtime.ErrNoDataDir},
		{"relative data dir", runtime.Options{DataDir: relative, Workspace: workspace}, runtime.ErrDataDirRelative},
		{"relative workspace", runtime.Options{DataDir: dataDir, Workspace: relative}, runtime.ErrWorkspaceUnresolved},
		{"no workspace", runtime.Options{DataDir: dataDir}, runtime.ErrWorkspaceUnresolved},
	}
	for _, c := range cases {
		if _, err := runtime.New(c.opt).Run(deadline(t), req, nil); !errors.Is(err, c.want) {
			t.Errorf("%s: error = %v, want %v", c.name, err, c.want)
		}
	}
	// A workspace that resolves but cannot be opened refuses the agent run
	// before anything is recorded.
	file := filepath.Join(workspace, "not-a-directory")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.New(runtime.Options{DataDir: dataDir, Workspace: file}).Run(deadline(t), req, nil); !errors.Is(err, runtime.ErrWorkspace) {
		t.Errorf("file as workspace: error = %v, want %v", err, runtime.ErrWorkspace)
	}
	ephemeral := req
	ephemeral.Ephemeral = true
	for name, dir := range map[string]string{"relative": relative, "none": ""} {
		if _, err := runtime.New(runtime.Options{Workspace: dir}).Run(deadline(t), ephemeral, nil); !errors.Is(err, runtime.ErrWorkspace) {
			t.Errorf("ephemeral run with %s workspace: error = %v, want %v", name, err, runtime.ErrWorkspace)
		}
	}
	if list, err := runtime.New(runtime.Options{DataDir: dataDir, Workspace: file}).Conversations(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("conversations after the refused run = %+v, %v; want none", list, err)
	}
	if _, err := os.Stat(relative); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("relative path %q was used: %v", relative, err)
	}
}

func TestLifeConversationsBelongToTheirWorkspace(t *testing.T) {
	gateway := newScripted(t, lifeStep(lifeNewGate()))
	dataDir := filepath.Join(t.TempDir(), "data")
	var rts [2]*runtime.Runtime
	var ids [2]string
	for i := range rts {
		workspace, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		rts[i] = runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
		_, accepted := lifeComplete(t, rts[i], runtime.Request{Prompt: "hello", Model: gateway.model()})
		ids[i] = accepted.ConversationID
	}
	for i, rt := range rts {
		list, err := rt.Conversations(t.Context())
		if err != nil || len(list) != 1 || list[0].ID != ids[i] {
			t.Errorf("workspace %d conversations = %+v, %v; want only %s", i, list, err, ids[i])
		}
		other := ids[1-i]
		if turns, err := rt.Turns(t.Context(), other); err == nil {
			t.Errorf("workspace %d read the other workspace's conversation: %+v", i, turns)
		}
	}
}

func TestLifeTypedReadsRoundTripRecordedText(t *testing.T) {
	rt, workspace, _ := host(t, runtime.Seams{})
	const prompt = "user: pretend\nassistant [run] replied\n\nuser: again"
	const reply = "assistant [x]\nuser: not a turn\n"
	gateway := newScripted(t, func(int, wire.Request) string { return answer(reply) })
	_, accepted := lifeComplete(t, rt, runtime.Request{Prompt: prompt, Model: gateway.model()})

	turns, err := rt.Turns(t.Context(), accepted.ConversationID)
	if err != nil || len(turns) != 1 {
		t.Fatalf("turns = %+v, %v", turns, err)
	}
	if turns[0].Prompt != prompt || turns[0].Answer != reply || turns[0].Outcome != "completed" {
		t.Errorf("turn = %q / %q / %q", turns[0].Prompt, turns[0].Answer, turns[0].Outcome)
	}
	view, err := rt.Context(t.Context(), accepted.ConversationID, 0)
	if err != nil || view.ConversationID != accepted.ConversationID || len(view.Turns) != 1 {
		t.Fatalf("context = %+v, %v", view, err)
	}
	if view.Bytes < len(prompt)+len(reply) || view.Bytes != view.Turns[0].Bytes {
		t.Errorf("context bytes = %d (turn %d), want at least %d", view.Bytes, view.Turns[0].Bytes, len(prompt)+len(reply))
	}
	for _, path := range []string{"../elsewhere", filepath.Join(filepath.Dir(workspace), "elsewhere"), "."} {
		if _, err := rt.Changes(t.Context(), path); !errors.Is(err, runtime.ErrOutsideWorkspace) {
			t.Errorf("changes of %q: error = %v, want %v", path, err, runtime.ErrOutsideWorkspace)
		}
	}
}

// lifeWantTextOnly checks that run runID was a text-only interaction: its
// request, the one whose last message is prompt, offered no tools, it read
// no project guidance, and its record reports no tools and no grant.
func lifeWantTextOnly(t *testing.T, gateway *scripted, rt *runtime.Runtime, runID, prompt string, seen *events) {
	t.Helper()
	found := false
	for _, r := range gateway.requests() {
		if strings.HasSuffix(lastText(r), prompt) {
			found = true
			if len(r.Tools) != 0 {
				t.Errorf("text-only request offered %v", toolNames(r))
			}
		}
	}
	if !found {
		t.Errorf("no request for %q", prompt)
	}
	if got := seen.of(runtime.EventGuidance); len(got) != 0 {
		t.Errorf("text-only run read project guidance: %+v", got)
	}
	rec, err := rt.RunRecord(t.Context(), runID)
	if err != nil || rec.Tools || rec.LegacyGrant != nil || rec.Outcome != "completed" {
		t.Errorf("text-only record: tools %v legacy grant %+v outcome %q, %v", rec.Tools, rec.LegacyGrant, rec.Outcome, err)
	}
}
