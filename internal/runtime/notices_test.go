package runtime_test

import (
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
)

// Steering an idle parent and rebuilding its children's results into a
// later turn, through the runtime directly. Gates hold the child; the
// tests synchronize on gates and events, never on time.

const steerLabel = "[Callosum steering "

// noticeCount counts the text blocks of req that carry child's result.
func noticeCount(req wire.Request, child string) int {
	n := 0
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if b.Type == soma.BlockText && strings.Contains(b.Text, delegNoticeHead+child) {
				n++
			}
		}
	}
	return n
}

// steered reports whether the last message of req delivers steering.
func steered(req wire.Request) bool { return strings.Contains(lastText(req), steerLabel) }

// rootYielded reports whether e is a yield of the root run.
func rootYielded(e runtime.Event) bool {
	return e.Kind == runtime.EventProgress && e.ParentRunID == "" && e.Progress.Kind == inference.EventDelegation &&
		e.Progress.Delegation.Phase == inference.DelegationYielded
}

// yieldObserver collects events and fires on[i] on the root's yield i+1.
// Run calls it serially.
func yieldObserver(seen *events, on ...*delegSignal) func(runtime.Event) {
	yields := 0
	return func(e runtime.Event) {
		seen.observe(e)
		if rootYielded(e) {
			if yields < len(on) {
				on[yields].fire()
			}
			yields++
		}
	}
}

// TestSteeringWakesIdleParent: a parent idles while its child's request is
// held. Steering recorded through another Runtime on the same data
// directory, as another process would, wakes it: its next request delivers
// the steering while the child is still held, with no request in between.
// The parent yields again, and the child's result, flagged as superseded,
// arrives once after the child is released.
func TestSteeringWakesIdleParent(t *testing.T) {
	rt, workspace, dataDir := host(t, runtime.Seams{})
	g := newDelegGate()
	steerReached := newDelegSignal()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, "CHECK-W"):
			g.hold()
			return answer("child finding")
		case delegHasNotice(req, ""):
			return answer("done")
		case steered(req):
			steerReached.fire()
			return answer("revised waiting")
		case delegReplies(req) == 0:
			return calls(delegBlock("d1", map[string]any{"brief": "CHECK-W"}))
		}
		return answer("waiting")
	})
	t.Cleanup(g.open)
	var seen events
	idle, idleAgain := newDelegSignal(), newDelegSignal()
	done := delegStart(deadline(t), rt, runtime.Request{Prompt: delegRootTask, Model: gateway.model()}, yieldObserver(&seen, idle, idleAgain))
	delegAwait(t, g.arrived, "the child's request")
	delegAwait(t, idle.ch, "the root's yield")
	rootRun := seen.accepted(t).RunID
	if n := len(delegRequests(gateway, delegRootTask)); n != 2 {
		t.Fatalf("%d root requests before steering, want 2", n)
	}

	other := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	receipt, err := other.Steer(t.Context(), rootRun, "check plan B instead", "steer-idle-1")
	if err != nil || receipt.InFlight != "none" {
		t.Fatalf("steer: %+v, %v", receipt, err)
	}
	delegAwait(t, steerReached.ch, "the steered request")
	if len(seen.of(runtime.EventChildSettled)) != 0 {
		t.Fatal("the child settled while held")
	}
	roots := delegRequests(gateway, delegRootTask)
	if len(roots) != 3 || !steered(roots[2]) || delegHasNotice(roots[2], "") {
		t.Fatalf("%d root requests; request 3 must deliver only the steering", len(roots))
	}
	delegAwait(t, idleAgain.ch, "the root's second yield")
	g.open()
	o := delegResult(t, done)
	if o.err != nil || o.res.Outcome != inference.OutcomeCompleted || !strings.HasSuffix(o.res.Text, "done") {
		t.Fatalf("run: %+v, %v", o.res, o.err)
	}
	childRun := delegOnly(t, &seen, runtime.EventChildAccepted).RunID
	roots = delegRequests(gateway, delegRootTask)
	if len(roots) != 4 || noticeCount(roots[3], childRun) != 1 {
		t.Fatalf("%d root requests; request 4 must carry the result once", len(roots))
	}
	if !strings.Contains(lastText(roots[3]), "[Superseded: the user steered this work after the brief was issued") {
		t.Errorf("result not flagged as superseded: %q", lastText(roots[3]))
	}
	yields := 0
	for _, e := range seen.of(runtime.EventProgress) {
		if rootYielded(e) {
			yields++
		}
	}
	if yields != 2 {
		t.Errorf("the root yielded %d times, want 2", yields)
	}
	rec := delegRecord(t, rt, rootRun)
	if len(rec.Steering) != 1 || rec.Steering[0].ID != receipt.ID || rec.Steering[0].State != "delivered" {
		t.Errorf("steering %+v", rec.Steering)
	}
	if len(rec.Children) != 1 || rec.Children[0].Notice != "delivered" || !rec.Children[0].Superseded {
		t.Errorf("child link %+v", rec.Children)
	}
}

// TestSteeringInTheOwningProcessWakesAtOnce: steering recorded through the
// Runtime that runs the tree wakes the idle parent without waiting for the
// store check, which this test sets beyond the test's bound.
func TestSteeringInTheOwningProcessWakesAtOnce(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{SteerCheck: time.Hour})
	g := newDelegGate()
	steerReached := newDelegSignal()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, "CHECK-N"):
			g.hold()
			return answer("child finding")
		case delegHasNotice(req, ""):
			return answer("done")
		case steered(req):
			steerReached.fire()
			return answer("revised waiting")
		case delegReplies(req) == 0:
			return calls(delegBlock("d1", map[string]any{"brief": "CHECK-N"}))
		}
		return answer("waiting")
	})
	t.Cleanup(g.open)
	var seen events
	idle := newDelegSignal()
	done := delegStart(deadline(t), rt, runtime.Request{Prompt: delegRootTask, Model: gateway.model()}, yieldObserver(&seen, idle))
	delegAwait(t, g.arrived, "the child's request")
	delegAwait(t, idle.ch, "the root's yield")

	if _, err := rt.Steer(t.Context(), seen.accepted(t).RunID, "check plan B instead", "steer-now-1"); err != nil {
		t.Fatalf("steer: %v", err)
	}
	delegAwait(t, steerReached.ch, "the steered request")
	if len(seen.of(runtime.EventChildSettled)) != 0 {
		t.Fatal("the child settled while held")
	}
	g.open()
	if o := delegResult(t, done); o.err != nil || o.res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", o.res, o.err)
	}
}

// TestResumeAfterCrashCarriesTheResultOnce: the owner dies after its
// child's result was delivered, while a later call of the parent is
// unconfirmed. Continuing the conversation recovers the parent, sends the
// result exactly once where it was delivered, attributed to the child and
// its call, and dispatches no child again.
func TestResumeAfterCrashCarriesTheResultOnce(t *testing.T) {
	for _, retained := range []bool{false, true} {
		name := "summarized"
		if retained {
			name = "retained"
		}
		t.Run(name, func(t *testing.T) {
			intents := 0
			crashing := runtime.Seams{Barrier: func(name string) {
				// The root's delegate call is the first intent, its list call
				// after the result the second; the child calls no tool.
				if name == "after-intent" {
					intents++
					if intents == 2 {
						panic(lifeCrash{})
					}
				}
			}}
			crashed, workspace, dataDir := host(t, crashing)
			gateway := newScripted(t, func(_ int, req wire.Request) string {
				switch {
				case strings.Contains(lastText(req), "NEXT-TURN"):
					return answer("resumed")
				case delegFrom(req, "CHECK-C"):
					return answer("child finding")
				case delegHasNotice(req, ""):
					return calls(callBlock("l1", "list", `{"path":"."}`))
				case delegReplies(req) == 0:
					return calls(delegBlock("d1", map[string]any{"brief": "CHECK-C"}))
				}
				return answer("waiting")
			})
			var dead events
			func() {
				defer func() {
					if r := recover(); r != (lifeCrash{}) {
						t.Fatalf("recovered %v, want the barrier's crash", r)
					}
				}()
				_, err := crashed.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: gateway.model(), Retain: retained}, dead.observe)
				t.Fatalf("run returned %v instead of crashing", err)
			}()
			accepted := dead.accepted(t)
			rootRun, childRun := accepted.RunID, delegOnly(t, &dead, runtime.EventChildAccepted).RunID
			if n := len(delegRequests(gateway, "CHECK-C")); n != 1 {
				t.Fatalf("%d child requests before the crash", n)
			}

			fresh := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
			var seen events
			res, err := fresh.Run(deadline(t), runtime.Request{Conversation: accepted.ConversationID, Prompt: "NEXT-TURN", Model: gateway.model()}, seen.observe)
			if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "resumed" {
				t.Fatalf("resume: %+v, %v", res, err)
			}
			if got := seen.of(runtime.EventRecovered); len(got) != 1 || got[0].RunID != rootRun || got[0].Recovery.Disposition != "interrupted" {
				t.Fatalf("recovered %+v, want only the root", got)
			}
			if len(seen.of(runtime.EventChildAccepted)) != 0 || len(delegRequests(gateway, "CHECK-C")) != 1 {
				t.Fatal("a child was dispatched again")
			}
			reqs := gateway.requests()
			last := reqs[len(reqs)-1]
			if n := noticeCount(last, ""); n != 1 || noticeCount(last, childRun) != 1 {
				t.Fatalf("the resumed request carries %d results, want the child's once", n)
			}
			var notice string
			at := -1
			for i, m := range last.Messages {
				if strings.Contains(m.Text(), delegNoticeHead+childRun) {
					notice, at = m.Text(), i
				}
			}
			if !strings.Contains(notice, delegNoticeHead+childRun+" (call d1) ended with outcome=completed.") || !strings.Contains(notice, "child finding") {
				t.Errorf("rebuilt result %q", notice)
			}
			if retained {
				// After the reply that yielded, before the reply its request got.
				if at < 1 || last.Messages[at-1].Text() != "waiting" || last.Messages[at+1].Role != soma.RoleAssistant {
					t.Errorf("result at message %d of %d", at, len(last.Messages))
				}
			} else if at != 0 || !strings.HasPrefix(notice, delegRootTask) {
				t.Errorf("result at message %d, want in the prompt's message", at)
			}
			rec := delegRecord(t, fresh, rootRun)
			if len(rec.Children) != 1 || rec.Children[0].RunID != childRun || rec.Children[0].Notice != "delivered" {
				t.Errorf("root children %+v", rec.Children)
			}
			if next := delegRecord(t, fresh, res.RunID); len(next.Children) != 0 {
				t.Errorf("the resumed run delegated %+v", next.Children)
			}
		})
	}
}

// TestResultSurvivesPressureAcrossRestarts: a retained conversation reads
// a large file, then delegates; the owner dies after the child's result was
// delivered, while a later read is unconfirmed. A fresh runtime continues
// under a limit the earlier turns exceed: it masks the old read, sends the
// child's result in full exactly once where it was delivered, and neither
// the child nor the unconfirmed read runs again. A turn after another
// restart keeps both: the mask from the store, the result once.
func TestResultSurvivesPressureAcrossRestarts(t *testing.T) {
	const limit = 16000
	finding := "child finding " + strings.Repeat("F", 3000)
	intents := 0
	crashing := runtime.Seams{Barrier: func(name string) {
		// The delegate call is the crashing runtime's first intent, the read
		// after the result its second; the child calls no tool.
		if name == "after-intent" {
			intents++
			if intents == 2 {
				panic(lifeCrash{})
			}
		}
	}}
	rt, workspace, dataDir := host(t, runtime.Seams{})
	files := maskFiles(t, workspace)
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		last := lastText(req)
		switch {
		case delegFrom(req, "CHECK-P"):
			return answer(finding)
		case strings.HasSuffix(last, "NEXT-TURN"), strings.HasSuffix(last, "THIRD-TURN"):
			return answer("resumed")
		case last == "read one.txt":
			return calls(callBlock("r-one", "read", `{"path":"one.txt"}`))
		case last == "DELEGATE":
			return calls(delegBlock("d1", map[string]any{"brief": "CHECK-P"}))
		case strings.Contains(last, delegNoticeHead):
			return calls(callBlock("r-two", "read", `{"path":"two.txt"}`))
		}
		return answer("waiting")
	})
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "read one.txt", Model: gateway.model(), Retain: true})
	conv := first.ConversationID

	crashed := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace, Seams: crashing})
	var dead events
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the barrier's crash", r)
			}
		}()
		_, err := crashed.Run(deadline(t), runtime.Request{Conversation: conv, Prompt: "DELEGATE", Model: gateway.model(), Retain: true}, dead.observe)
		t.Fatalf("run returned %v instead of crashing", err)
	}()
	childRun := delegOnly(t, &dead, runtime.EventChildAccepted).RunID
	childRequests := len(delegRequests(gateway, "CHECK-P"))

	// sendsOnce checks one request of a continuation: one.txt masked, the
	// result in full exactly once after the reply that yielded, and no
	// content of the unconfirmed read.
	sendsOnce := func(label string, req wire.Request) {
		t.Helper()
		if res := resultOf(req, "r-one"); !strings.HasPrefix(res, "[Callosum: this tool result was masked") || strings.Contains(res, files["one"][:100]) {
			t.Errorf("%s sends one.txt as %.120q", label, res)
		}
		if n := noticeCount(req, ""); n != 1 || noticeCount(req, childRun) != 1 {
			t.Fatalf("%s carries %d results, want the child's once", label, n)
		}
		for i, m := range req.Messages {
			if strings.Contains(m.Text(), delegNoticeHead+childRun) {
				if !strings.Contains(m.Text(), finding) || m.Role != soma.RoleUser || req.Messages[i-1].Text() != "waiting" ||
					req.Messages[i+1].Role != soma.RoleAssistant {
					t.Errorf("%s sends the result at message %d of %d: %.120q", label, i, len(req.Messages), m.Text())
				}
			}
		}
		if res := resultOf(req, "r-two"); strings.Contains(res, files["two"][:100]) {
			t.Errorf("%s sends the unconfirmed read's content", label)
		}
	}

	fresh := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	var seen events
	res, err := fresh.Run(deadline(t), runtime.Request{Conversation: conv, Prompt: "NEXT-TURN", Model: gateway.model(), Retain: true, MaxContextBytes: limit}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || res.Text != "resumed" {
		t.Fatalf("resume: %+v, %v", res, err)
	}
	if got := contextEvents(&seen); len(got) != 1 || got[0].Masked != 1 || got[0].ContextBytes > limit {
		t.Fatalf("context events = %+v", got)
	}
	reqs := gateway.requests()
	sendsOnce("the resumed request", reqs[len(reqs)-1])

	again := runtime.New(runtime.Options{DataDir: dataDir, Workspace: workspace})
	third, err := again.Run(deadline(t), runtime.Request{Conversation: conv, Prompt: "THIRD-TURN", Model: gateway.model(), Retain: true}, nil)
	if err != nil || third.Outcome != inference.OutcomeCompleted {
		t.Fatalf("third turn: %+v, %v", third, err)
	}
	reqs = gateway.requests()
	sendsOnce("the third turn", reqs[len(reqs)-1])

	if len(seen.of(runtime.EventChildAccepted)) != 0 || len(delegRequests(gateway, "CHECK-P")) != childRequests {
		t.Error("the child ran again")
	}
	for _, id := range []string{res.RunID, third.RunID} {
		if rec := delegRecord(t, again, id); len(rec.Calls) != 0 || len(rec.Children) != 0 {
			t.Errorf("run %s replayed work: calls %+v, children %+v", id, rec.Calls, rec.Children)
		}
	}
	if link := delegRecord(t, again, dead.accepted(t).RunID).Children; len(link) != 1 || link[0].Notice != "delivered" {
		t.Errorf("child link %+v", link)
	}
}

// TestResumeCarriesALateResult: a child that settles while its completed
// parent drains leaves an undelivered result. The next turn of the
// conversation sends it once, labeled as never received by that parent,
// and the child does not run again.
func TestResumeCarriesALateResult(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := newDelegGate()
	gateway := delegForced(t, g)
	var seen events
	draining := newDelegSignal()
	done := delegStart(deadline(t), rt, delegForcedRequest(gateway), delegObserver(&seen, runtime.EventDraining, draining))
	// Hold the child until the parent has completed, so it settles during the drain.
	delegAwait(t, draining.ch, "draining")
	g.open()
	o := delegResult(t, done)
	if o.err != nil || o.res.Outcome != inference.OutcomeCompleted {
		t.Fatalf("run: %+v, %v", o.res, o.err)
	}
	accepted := seen.accepted(t)
	childRun := delegOnly(t, &seen, runtime.EventChildAccepted).RunID
	if link := delegRecord(t, rt, accepted.RunID).Children; len(link) != 1 || link[0].Notice != "undelivered" {
		t.Fatalf("child link %+v", link)
	}
	childRequests := len(delegRequests(gateway, "CHECK-D"))
	next, err := rt.Run(deadline(t), runtime.Request{Conversation: accepted.ConversationID, Prompt: "LATER", Model: gateway.model()}, nil)
	if err != nil || next.Outcome != inference.OutcomeCompleted {
		t.Fatalf("next turn: %+v, %v", next, err)
	}
	reqs := gateway.requests()
	last := reqs[len(reqs)-1]
	if noticeCount(last, "") != 1 || noticeCount(last, childRun) != 1 {
		t.Fatalf("the next turn carries %d results", noticeCount(last, ""))
	}
	text := lastText(last)
	if !strings.Contains(text, "had ended, which never received it") || !strings.Contains(text, "child answer") || !strings.HasSuffix(text, "LATER") {
		t.Errorf("late result %q", text)
	}
	if len(delegRequests(gateway, "CHECK-D")) != childRequests {
		t.Error("the child ran again")
	}
}
