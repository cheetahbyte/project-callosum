package runtime_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/soma"
	"github.com/cheetahbyte/soma/pkg/wire"
	_ "modernc.org/sqlite"
)

// Delegation tree tests through Runtime.Run. The root and its children
// share one scripted gateway, which serves them concurrently: a request
// belongs to the run whose first message holds a marker (the root prompt
// or a child's brief). Gates hold a child's request inside the gateway;
// the tests synchronize on gates and events, never on time.

const (
	delegRootTask   = "ROOT-TASK"
	delegNoticeHead = "[Callosum delegated result: child run "
)

// delegFrom reports whether req belongs to the run whose prompt holds marker.
func delegFrom(req wire.Request, marker string) bool {
	return len(req.Messages) > 0 && strings.Contains(req.Messages[0].Text(), marker)
}

// delegReplies counts the earlier replies of the run that req sends.
func delegReplies(req wire.Request) int {
	n := 0
	for _, m := range req.Messages {
		if m.Role == soma.RoleAssistant {
			n++
		}
	}
	return n
}

// delegHasNotice reports whether req carries the delegated result of child
// (any child when child is "").
func delegHasNotice(req wire.Request, child string) bool {
	for _, m := range req.Messages {
		if m.Role == soma.RoleUser && strings.Contains(m.Text(), delegNoticeHead+child) {
			return true
		}
	}
	return false
}

// delegBlock is a delegate tool call with args.
func delegBlock(id string, args map[string]any) string {
	b, err := json.Marshal(args)
	if err != nil {
		panic(err)
	}
	return callBlock(id, "delegate", string(b))
}

// delegRequests returns the requests of the run whose prompt holds marker.
func delegRequests(g *scripted, marker string) []wire.Request {
	var out []wire.Request
	for _, r := range g.requests() {
		if delegFrom(r, marker) {
			out = append(out, r)
		}
	}
	return out
}

// delegToolResult returns the tool message answering callID in req.
func delegToolResult(t *testing.T, req wire.Request, callID string) soma.Message {
	t.Helper()
	for _, m := range req.Messages {
		if m.Role == soma.RoleTool && m.CallID == callID {
			return m
		}
	}
	t.Fatalf("no tool result for call %s", callID)
	return soma.Message{}
}

func delegToolNames(req wire.Request) []string {
	names := make([]string, len(req.Tools))
	for i, tool := range req.Tools {
		names[i] = tool.Name
	}
	return names
}

// delegGate holds requests inside the gateway until it is opened. Open it
// on cleanup after newScripted, so that held handlers return before the
// server closes.
type delegGate struct {
	arrived     chan struct{} // closed when the first request is held
	release     chan struct{}
	arriveOnce  sync.Once
	releaseOnce sync.Once
}

func newDelegGate() *delegGate {
	return &delegGate{arrived: make(chan struct{}), release: make(chan struct{})}
}

// hold blocks until the gate is opened. It runs on a gateway goroutine.
func (g *delegGate) hold() {
	g.arriveOnce.Do(func() { close(g.arrived) })
	<-g.release
}

func (g *delegGate) open() { g.releaseOnce.Do(func() { close(g.release) }) }

// delegSignal is a channel closed at most once.
type delegSignal struct {
	ch   chan struct{}
	once sync.Once
}

func newDelegSignal() *delegSignal { return &delegSignal{ch: make(chan struct{})} }

func (s *delegSignal) fire() { s.once.Do(func() { close(s.ch) }) }

// delegAwait fails the test unless ch is closed within the test's bound.
func delegAwait(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(20 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

type delegOutcome struct {
	res inference.Result
	err error
}

// delegStart runs req in the background and returns its outcome channel.
func delegStart(ctx context.Context, rt *runtime.Runtime, req runtime.Request, observe func(runtime.Event)) <-chan delegOutcome {
	done := make(chan delegOutcome, 1)
	go func() {
		res, err := rt.Run(ctx, req, observe)
		done <- delegOutcome{res, err}
	}()
	return done
}

func delegResult(t *testing.T, done <-chan delegOutcome) delegOutcome {
	t.Helper()
	select {
	case o := <-done:
		return o
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for Run to return")
	}
	return delegOutcome{}
}

// delegAll returns every event seen so far, in order.
func delegAll(e *events) []runtime.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]runtime.Event(nil), e.all...)
}

// delegIndex returns the position of the first event of kind for run, or -1.
func delegIndex(all []runtime.Event, kind runtime.EventKind, runID string) int {
	return slices.IndexFunc(all, func(e runtime.Event) bool { return e.Kind == kind && e.RunID == runID })
}

// delegOnly returns the single event of kind, failing otherwise.
func delegOnly(t *testing.T, seen *events, kind runtime.EventKind) runtime.Event {
	t.Helper()
	got := seen.of(kind)
	if len(got) != 1 {
		t.Fatalf("%s events = %d, want 1", kind, len(got))
	}
	return got[0]
}

func delegRecord(t *testing.T, rt *runtime.Runtime, runID string) runtime.RunRecord {
	t.Helper()
	rec, err := rt.RunRecord(t.Context(), runID)
	if err != nil {
		t.Fatalf("record of %s: %v", runID, err)
	}
	return rec
}

// TestDelegatedChildResultReachesParent: a root with a write grant
// delegates a read-only brief. The child runs with only the brief and the
// read-only tools, settles, and its result reaches the root once, in a
// later request; the root then completes. The child's record names its
// parent and holds read-only access.
func TestDelegatedChildResultReachesParent(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	brief := "CHECK-A list the workspace"
	g := newDelegGate()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, "CHECK-A"):
			g.hold() // until the root gave its final reply
			return answer("ok CHECK-A finding")
		case delegHasNotice(req, ""):
			return answer("root done")
		case delegReplies(req) == 0:
			return calls(delegBlock("d1", map[string]any{"brief": brief, "tools": "read_only"}))
		}
		g.open()
		return answer("waiting")
	})
	t.Cleanup(g.open)
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: gateway.model(), Access: inference.AccessWrite}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || !strings.HasSuffix(res.Text, "root done") {
		t.Fatalf("run: %+v, %v", res, err)
	}
	rootRun := seen.accepted(t).RunID

	accepted := delegOnly(t, &seen, runtime.EventChildAccepted)
	childRun := accepted.RunID
	if accepted.ParentRunID != rootRun || accepted.Child.Depth != 1 || accepted.Child.Grant != "read_only" || accepted.Child.AllowDelegation {
		t.Errorf("child accepted: parent %s, %+v", accepted.ParentRunID, *accepted.Child)
	}
	settled := delegOnly(t, &seen, runtime.EventChildSettled)
	if settled.RunID != childRun || settled.ParentRunID != rootRun || settled.Child.Outcome != "completed" || settled.Child.Requests != 1 || settled.Child.ParentTerminal {
		t.Errorf("child settled: %+v", *settled.Child)
	}
	childProgress := 0
	for _, e := range seen.of(runtime.EventProgress) {
		if e.RunID != childRun {
			continue
		}
		childProgress++
		if e.ParentRunID != rootRun {
			t.Errorf("child progress attributed to parent %q", e.ParentRunID)
		}
		if e.Progress.Kind == inference.EventText {
			t.Error("a child's text was emitted")
		}
	}
	if childProgress == 0 {
		t.Error("no progress of the child")
	}

	roots, children := delegRequests(gateway, delegRootTask), delegRequests(gateway, "CHECK-A")
	if len(roots) != 3 || len(children) != 1 {
		t.Fatalf("%d root and %d child requests, want 3 and 1", len(roots), len(children))
	}
	child := children[0]
	if len(child.Messages) != 1 || child.Messages[0].Text() != brief {
		t.Errorf("the child was sent more than its brief: %d messages", len(child.Messages))
	}
	if names := delegToolNames(child); !slices.Equal(names, []string{"list", "read", "find", "grep"}) {
		t.Errorf("child offered %v", names)
	}
	if m := delegToolResult(t, roots[1], "d1"); m.IsError || !strings.Contains(m.Text(), childRun) {
		t.Errorf("delegate result: error %v %q", m.IsError, m.Text())
	}
	for i, r := range roots {
		if got, want := delegHasNotice(r, childRun), i == 2; got != want {
			t.Errorf("root request %d carries the result: %v, want %v", i+1, got, want)
		}
	}
	if !strings.Contains(lastText(roots[2]), "ok CHECK-A finding") || !strings.Contains(lastText(roots[2]), "outcome=completed") {
		t.Errorf("delivered result %q", lastText(roots[2]))
	}

	childRec := delegRecord(t, rt, childRun)
	if childRec.DelegatedBy != rootRun || childRec.Depth != 1 || childRec.Initiator != string(runtime.InitiatorDelegation) || childRec.Outcome != "completed" {
		t.Errorf("child record: delegated by %q depth %d initiator %q outcome %q", childRec.DelegatedBy, childRec.Depth, childRec.Initiator, childRec.Outcome)
	}
	if childRec.Grant.Mode != "read_only" || childRec.Grant.Via != "delegation" {
		t.Errorf("child grant %+v", childRec.Grant)
	}
	rootRec := delegRecord(t, rt, rootRun)
	if rootRec.Outcome != "completed" || len(rootRec.Children) != 1 {
		t.Fatalf("root record: outcome %q children %+v", rootRec.Outcome, rootRec.Children)
	}
	if link := rootRec.Children[0]; link.RunID != childRun || link.Outcome != "completed" || link.Notice != "delivered" || link.Mode != "read_only" || link.CallID != "d1" {
		t.Errorf("child link %+v", link)
	}
}

// TestDelegationRefusedStartsNoChild: asking for a child with more than
// read-only tools, and asking a child that holds no tools for a read-only
// grandchild, are both refused. No run starts for either, the model is
// told so, and every run still ends normally.
func TestDelegationRefusedStartsNoChild(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, "CHILD-W"), delegFrom(req, "GRAND-RO"):
			return answer("must not run")
		case delegFrom(req, "CHILD-N"):
			if delegReplies(req) == 0 {
				return calls(delegBlock("n1", map[string]any{"brief": "GRAND-RO", "tools": "read_only"}))
			}
			return answer("none done")
		case delegReplies(req) == 0:
			return calls(
				delegBlock("d1", map[string]any{"brief": "CHILD-W", "tools": "allow_write"}),
				delegBlock("d2", map[string]any{"brief": "CHILD-N", "tools": "none", "allow_delegation": true}))
		case delegHasNotice(req, ""):
			return answer("root done")
		}
		return answer("waiting")
	})
	var seen events
	res, err := rt.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: gateway.model(), Access: inference.AccessReadOnly}, seen.observe)
	if err != nil || res.Outcome != inference.OutcomeCompleted || !strings.HasSuffix(res.Text, "root done") {
		t.Fatalf("run: %+v, %v", res, err)
	}
	rootRun := seen.accepted(t).RunID

	roots := delegRequests(gateway, delegRootTask)
	if len(roots) < 2 {
		t.Fatalf("%d root requests", len(roots))
	}
	if m := delegToolResult(t, roots[1], "d1"); !m.IsError || !strings.Contains(m.Text(), `"tools" must be one of "none", "read_only"`) {
		t.Errorf("allow_write child: error %v %q", m.IsError, m.Text())
	}
	nones := delegRequests(gateway, "CHILD-N")
	if len(nones) != 2 {
		t.Fatalf("%d requests of the no-tools child, want 2", len(nones))
	}
	if m := delegToolResult(t, nones[1], "n1"); !m.IsError || !strings.HasPrefix(m.Text(), "delegation refused: ") ||
		!strings.Contains(m.Text(), "requested tools exceed the delegable authority") {
		t.Errorf("read-only grandchild: error %v %q", m.IsError, m.Text())
	}
	for _, marker := range []string{"CHILD-W", "GRAND-RO"} {
		if n := len(delegRequests(gateway, marker)); n != 0 {
			t.Errorf("refused %s sent %d requests", marker, n)
		}
	}

	accepted := delegOnly(t, &seen, runtime.EventChildAccepted)
	noneRun := accepted.RunID
	if accepted.ParentRunID != rootRun || accepted.Child.Grant != "none" || !accepted.Child.AllowDelegation {
		t.Errorf("accepted child: parent %s %+v", accepted.ParentRunID, *accepted.Child)
	}
	if settled := delegOnly(t, &seen, runtime.EventChildSettled); settled.RunID != noneRun || settled.Child.Outcome != "completed" {
		t.Errorf("settled %s %+v", settled.RunID, *settled.Child)
	}
	rootRec := delegRecord(t, rt, rootRun)
	if rootRec.Outcome != "completed" || len(rootRec.Children) != 1 || rootRec.Children[0].RunID != noneRun {
		t.Errorf("root record: outcome %q children %+v", rootRec.Outcome, rootRec.Children)
	}
	noneRec := delegRecord(t, rt, noneRun)
	if noneRec.Outcome != "completed" || len(noneRec.Children) != 0 || noneRec.Grant.Mode != "none" {
		t.Errorf("no-tools child record: outcome %q children %+v grant %+v", noneRec.Outcome, noneRec.Children, noneRec.Grant)
	}
}

// TestCancelStopsChildSubtree: cancelling the context of Run while the
// root idles on a child held in the gateway records the stop of the
// subtree, cancels the child, and returns only once the child settled.
// The child's request stays held: the scripted gateway cannot answer the
// client's abort, so the child settles when the client's abort bound
// (5s) ends the stream.
func TestCancelStopsChildSubtree(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := newDelegGate()
	rootFinal := newDelegSignal()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, "CHECK-K"):
			g.hold()
			return answer("too late")
		case delegReplies(req) == 0:
			return calls(delegBlock("d1", map[string]any{"brief": "CHECK-K"}))
		}
		rootFinal.fire()
		return answer("waiting")
	})
	t.Cleanup(g.open)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	var seen events
	done := delegStart(ctx, rt, runtime.Request{Prompt: delegRootTask, Model: gateway.model(), Access: inference.AccessReadOnly}, seen.observe)
	delegAwait(t, g.arrived, "the child's request")
	delegAwait(t, rootFinal.ch, "the root's final reply")
	cancel()
	o := delegResult(t, done)
	if o.err != nil || o.res.Outcome != inference.OutcomeCancelled {
		t.Fatalf("run: %+v, %v", o.res, o.err)
	}
	rootRun := seen.accepted(t).RunID
	childRun := delegOnly(t, &seen, runtime.EventChildAccepted).RunID

	all := delegAll(&seen)
	stop := delegIndex(all, runtime.EventSubtreeStopped, rootRun)
	settledAt := delegIndex(all, runtime.EventChildSettled, childRun)
	if stop < 0 || all[stop].Stopped != 1 {
		t.Fatalf("no subtree stop of the root recorded: %+v", seen.of(runtime.EventSubtreeStopped))
	}
	if settledAt < 0 {
		t.Fatal("Run returned before the child settled")
	}
	if settledAt < stop {
		t.Error("the child settled before the stop of its subtree was recorded")
	}
	if c := all[settledAt].Child; c.Outcome != "cancelled" || !c.ParentTerminal || c.Requests != 1 {
		t.Errorf("child settled %+v", *c)
	}
	if r, c := len(delegRequests(gateway, delegRootTask)), len(delegRequests(gateway, "CHECK-K")); r != 2 || c != 1 {
		t.Errorf("%d root and %d child requests, want 2 and 1", r, c)
	}

	rootRec := delegRecord(t, rt, rootRun)
	if rootRec.Outcome != "cancelled" || !rootRec.CancelAccepted || len(rootRec.Children) != 1 {
		t.Fatalf("root record: outcome %q cancel accepted %v children %+v", rootRec.Outcome, rootRec.CancelAccepted, rootRec.Children)
	}
	if link := rootRec.Children[0]; link.RunID != childRun || link.Outcome != "cancelled" || link.Notice != "undelivered" {
		t.Errorf("child link %+v", link)
	}
	if childRec := delegRecord(t, rt, childRun); childRec.Outcome != "cancelled" || !childRec.CancelAccepted || childRec.DelegatedBy != rootRun {
		t.Errorf("child record: outcome %q cancel accepted %v delegated by %q", childRec.Outcome, childRec.CancelAccepted, childRec.DelegatedBy)
	}
}

// delegForced is a root that delegates a held child with CHECK-D and
// completes with its second request, the last its budget of two allows.
func delegForced(t *testing.T, g *delegGate) *scripted {
	t.Helper()
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		switch {
		case delegFrom(req, "CHECK-D"):
			g.hold()
			return answer("child answer")
		case delegReplies(req) == 0:
			return calls(delegBlock("d1", map[string]any{"brief": "CHECK-D"}))
		}
		return answer("forced answer")
	})
	t.Cleanup(g.open)
	return gateway
}

// delegForcedRequest asks for the root of delegForced.
func delegForcedRequest(gateway *scripted) runtime.Request {
	model := gateway.model()
	model.Budget.MaxRequests = 2
	return runtime.Request{Prompt: delegRootTask, Model: model, Access: inference.AccessReadOnly}
}

// delegObserver collects events and fires on the first event of kind.
func delegObserver(seen *events, kind runtime.EventKind, on *delegSignal) func(runtime.Event) {
	return func(e runtime.Event) {
		seen.observe(e)
		if e.Kind == kind {
			on.fire()
		}
	}
}

// TestCompletedRootDrainsChild: a root that completes while its child
// works reports its final result in EventDraining, then waits for the
// child; Run returns that result after EventDrained.
func TestCompletedRootDrainsChild(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := newDelegGate()
	gateway := delegForced(t, g)
	var seen events
	draining := newDelegSignal()
	done := delegStart(deadline(t), rt, delegForcedRequest(gateway), delegObserver(&seen, runtime.EventDraining, draining))
	delegAwait(t, draining.ch, "draining")
	if len(seen.of(runtime.EventChildSettled)) != 0 || len(seen.of(runtime.EventDrained)) != 0 {
		t.Fatal("the child settled while held")
	}
	g.open()
	o := delegResult(t, done)
	if o.err != nil || o.res.Outcome != inference.OutcomeCompleted || o.res.Text != "forced answer" {
		t.Fatalf("run: %+v, %v", o.res, o.err)
	}
	rootRun := seen.accepted(t).RunID
	childRun := delegOnly(t, &seen, runtime.EventChildAccepted).RunID

	drain := delegOnly(t, &seen, runtime.EventDraining)
	if drain.RunID != rootRun || drain.Outstanding < 1 || drain.Result == nil {
		t.Fatalf("draining: run %s outstanding %d result %v", drain.RunID, drain.Outstanding, drain.Result)
	}
	if drain.Result.Outcome != inference.OutcomeCompleted || drain.Result.Text != o.res.Text || drain.Result.RunID != o.res.RunID {
		t.Errorf("draining result %+v, returned %+v", *drain.Result, o.res)
	}
	all := delegAll(&seen)
	drainingAt, settledAt, drainedAt := delegIndex(all, runtime.EventDraining, rootRun), delegIndex(all, runtime.EventChildSettled, childRun), delegIndex(all, runtime.EventDrained, rootRun)
	if drainingAt >= settledAt || settledAt >= drainedAt {
		t.Fatalf("order: draining %d, child settled %d, drained %d", drainingAt, settledAt, drainedAt)
	}
	if c := all[settledAt].Child; c.Outcome != "completed" || !c.ParentTerminal {
		t.Errorf("child settled %+v", *c)
	}
	if d := all[drainedAt]; d.Interrupted || d.Stopped != 0 {
		t.Errorf("drained: interrupted %v stopped %d", d.Interrupted, d.Stopped)
	}
	if n := len(delegRequests(gateway, delegRootTask)); n != 2 {
		t.Errorf("%d root requests, want 2", n)
	}

	rootRec := delegRecord(t, rt, rootRun)
	if rootRec.Outcome != "completed" || len(rootRec.Children) != 1 {
		t.Fatalf("root record: outcome %q children %+v", rootRec.Outcome, rootRec.Children)
	}
	if link := rootRec.Children[0]; link.RunID != childRun || link.Outcome != "completed" || link.Notice != "undelivered" {
		t.Errorf("child link %+v", link)
	}
}

// TestDrainInterruptKeepsRootOutcome: cancelling the context while a
// completed root drains stops the child first and reports so; the root's
// recorded outcome stays completed.
func TestDrainInterruptKeepsRootOutcome(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	g := newDelegGate()
	gateway := delegForced(t, g)
	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	var seen events
	draining := newDelegSignal()
	done := delegStart(ctx, rt, delegForcedRequest(gateway), delegObserver(&seen, runtime.EventDraining, draining))
	delegAwait(t, draining.ch, "draining")
	delegAwait(t, g.arrived, "the child's request")
	cancel()
	o := delegResult(t, done)
	if o.err != nil || o.res.Outcome != inference.OutcomeCompleted || o.res.Text != "forced answer" {
		t.Fatalf("run: %+v, %v", o.res, o.err)
	}
	rootRun := seen.accepted(t).RunID
	childRun := delegOnly(t, &seen, runtime.EventChildAccepted).RunID

	all := delegAll(&seen)
	settledAt, drainedAt := delegIndex(all, runtime.EventChildSettled, childRun), delegIndex(all, runtime.EventDrained, rootRun)
	if settledAt < 0 || drainedAt < settledAt {
		t.Fatalf("order: child settled %d, drained %d", settledAt, drainedAt)
	}
	if d := all[drainedAt]; !d.Interrupted || d.Stopped < 1 {
		t.Errorf("drained: interrupted %v stopped %d", d.Interrupted, d.Stopped)
	}
	if c := all[settledAt].Child; c.Outcome != "cancelled" || !c.ParentTerminal {
		t.Errorf("child settled %+v", *c)
	}
	rootRec := delegRecord(t, rt, rootRun)
	if rootRec.Outcome != "completed" || len(rootRec.Children) != 1 {
		t.Fatalf("root record: outcome %q children %+v", rootRec.Outcome, rootRec.Children)
	}
	if link := rootRec.Children[0]; link.RunID != childRun || link.Outcome != "cancelled" || link.Notice != "undelivered" {
		t.Errorf("child link %+v", link)
	}
	if childRec := delegRecord(t, rt, childRun); childRec.Outcome != "cancelled" || !childRec.CancelAccepted {
		t.Errorf("child record: outcome %q cancel accepted %v", childRec.Outcome, childRec.CancelAccepted)
	}
}

// delegLock holds the write lock of a history database from a second
// connection once take is called, until release.
type delegLock struct {
	t    *testing.T
	path string
	mu   sync.Mutex
	db   *sql.DB
	tx   *sql.Tx
}

// take begins an immediate write transaction. It runs on a run's
// goroutine, so it reports failures with t.Error.
func (l *delegLock) take() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tx != nil {
		return
	}
	db, err := sql.Open("sqlite", "file:"+l.path+"?_txlock=immediate&_pragma=busy_timeout(5000)")
	if err != nil {
		l.t.Error(err)
		return
	}
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		_ = db.Close()
		l.t.Error(err)
		return
	}
	l.db, l.tx = db, tx
}

func (l *delegLock) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tx != nil {
		_ = l.tx.Rollback()
		_ = l.db.Close()
		l.tx, l.db = nil, nil
	}
}

// TestDelegationAdmissionStoreFailure: when the admission of a child
// cannot commit, no child starts, Run reports ErrStoreFailed and the
// root's record stays without a terminal outcome.
func TestDelegationAdmissionStoreFailure(t *testing.T) {
	lock := &delegLock{t: t}
	t.Cleanup(lock.release)
	seams := runtime.Seams{
		Barrier: func(name string) {
			if name == "before-admission-commit" {
				lock.take()
			}
		},
		StoreWait: 300 * time.Millisecond,
	}
	rt, _, dataDir := host(t, seams)
	lock.path = filepath.Join(dataDir, "history.db")
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		if delegFrom(req, delegRootTask) && delegReplies(req) == 0 {
			return calls(delegBlock("d1", map[string]any{"brief": "CHECK-C"}))
		}
		return answer("ok")
	})
	var seen events
	_, err := rt.Run(deadline(t), runtime.Request{Prompt: delegRootTask, Model: gateway.model(), Access: inference.AccessReadOnly}, seen.observe)
	if !errors.Is(err, runtime.ErrStoreFailed) {
		t.Fatalf("run error %v, want %v", err, runtime.ErrStoreFailed)
	}
	rootRun := seen.accepted(t).RunID
	if n := len(seen.of(runtime.EventChildAccepted)); n != 0 {
		t.Errorf("%d children accepted", n)
	}
	if n := len(delegRequests(gateway, "CHECK-C")); n != 0 {
		t.Errorf("the child sent %d requests", n)
	}
	lock.release()
	rec := delegRecord(t, rt, rootRun)
	if rec.Outcome != "" || len(rec.Children) != 0 {
		t.Errorf("root record: outcome %q children %+v", rec.Outcome, rec.Children)
	}
}
