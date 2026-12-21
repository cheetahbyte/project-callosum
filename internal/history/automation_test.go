package history

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

var trigger = time.Date(2027, 1, 15, 2, 0, 0, 0, time.UTC)

// scheduled returns a valid automation under request ID req.
func scheduled(req string) Automation {
	return Automation{
		RequestID: req, Workspace: "/ws", Computer: "host-a", User: "501",
		Fingerprint: strings.Repeat("ab", 32), At: trigger, Deadline: trigger.Add(30 * time.Second), Timeout: 5 * time.Minute,
	}
}

func accept(t *testing.T, s *Store, a Automation) (*AutomationRun, AutomationRecord) {
	t.Helper()
	r, rec, err := s.AcceptAutomation(context.Background(), a)
	if err != nil {
		t.Fatalf("AcceptAutomation: %v", err)
	}
	if r == nil {
		t.Fatal("AcceptAutomation returned no run for a new request")
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, rec
}

func find(t *testing.T, s *Store, req string) AutomationRecord {
	t.Helper()
	rec, ok, err := s.FindAutomation(context.Background(), req)
	if err != nil || !ok {
		t.Fatalf("FindAutomation(%q) = %v, %v", req, ok, err)
	}
	return rec
}

func TestAcceptedAutomationIsDurableAndReadableAfterReopen(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	r, rec := accept(t, s, scheduled("nightly-001"))
	if !isID(r.RunID) || rec.RunID != r.RunID {
		t.Fatalf("run ID %q, record %q", r.RunID, rec.RunID)
	}
	want := AutomationRecord{
		RunID: r.RunID, RequestID: "nightly-001", Workspace: "/ws", Computer: "host-a", User: "501",
		Fingerprint: strings.Repeat("ab", 32), At: trigger, Deadline: trigger.Add(30 * time.Second), Timeout: 5 * time.Minute,
		State: "waiting", Live: true,
	}
	got := rec
	got.StartedAt = time.Time{}
	if !sameRecord(got, want) {
		t.Fatalf("accepted record = %+v\nwant %+v", got, want)
	}
	if rec.StartedAt.IsZero() {
		t.Fatal("accepted record has no start time")
	}
	must(t, r.Close())
	must(t, s.Close())

	reopened := find(t, open(t, dir), "nightly-001")
	rec.Live = false // its owner closed it
	if !sameRecord(reopened, rec) {
		t.Fatalf("after reopen = %+v\nwant %+v", reopened, rec)
	}
	if _, ok, err := open(t, dir).FindAutomation(context.Background(), "other"); ok || err != nil {
		t.Fatalf("unknown request found: %v, %v", ok, err)
	}
}

// sameRecord compares records with time.Equal semantics.
func sameRecord(a, b AutomationRecord) bool {
	eq := func(x, y time.Time) bool { return x.Equal(y) }
	ptrEq := func(x, y *int) bool { return (x == nil) == (y == nil) && (x == nil || *x == *y) }
	recEq := func(x, y *AutomationRecovery) bool {
		return (x == nil) == (y == nil) && (x == nil || (x.RunID == y.RunID && x.RequestID == y.RequestID &&
			x.Disposition == y.Disposition && x.Launch == y.Launch && eq(x.DecidedAt, y.DecidedAt)))
	}
	return a.RunID == b.RunID && a.RequestID == b.RequestID && a.Workspace == b.Workspace && a.Computer == b.Computer &&
		a.User == b.User && a.Fingerprint == b.Fingerprint && eq(a.At, b.At) && eq(a.Deadline, b.Deadline) &&
		a.Timeout == b.Timeout && a.State == b.State && a.Outcome == b.Outcome && eq(a.IntentAt, b.IntentAt) &&
		eq(a.StoppingAt, b.StoppingAt) && a.Disposition == b.Disposition && a.Reason == b.Reason &&
		a.Launched == b.Launched && ptrEq(a.ExitCode, b.ExitCode) && a.Live == b.Live && recEq(a.Recovery, b.Recovery) &&
		eq(a.StartedAt, b.StartedAt) && eq(a.FinishedAt, b.FinishedAt)
}

func TestExactResendReportsTheOriginalRun(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	r, rec := accept(t, s, scheduled("nightly-001"))

	check := func(when string, want AutomationRecord) {
		t.Helper()
		before := dumpAll(t, dir)
		again, got, err := s.AcceptAutomation(ctx, scheduled("nightly-001"))
		if err != nil || again != nil {
			t.Fatalf("%s: resend = %v, %v; want the original record and no run", when, again, err)
		}
		if !sameRecord(got, want) {
			t.Fatalf("%s: resend record = %+v\nwant %+v", when, got, want)
		}
		if dumpAll(t, dir) != before {
			t.Fatalf("%s: a resend wrote to the store", when)
		}
	}

	live := rec
	live.Live = true
	check("while the owner lives", live)
	// Another open of the store, as a second process would have.
	again, got, err := open(t, dir).AcceptAutomation(ctx, scheduled("nightly-001"))
	if err != nil || again != nil || !sameRecord(got, live) {
		t.Fatalf("resend from another open = %v, %+v, %v", again, got, err)
	}

	must(t, r.Settle(ctx, "missed", "", false, nil))
	settled := find(t, s, "nightly-001")
	if settled.Outcome != "failed" || settled.Disposition != "missed" || settled.Live {
		t.Fatalf("settled record = %+v", settled)
	}
	check("after settlement", settled)

	// Owner loss: a run closed without settling.
	lost, _ := accept(t, s, scheduled("nightly-002"))
	must(t, lost.Close())
	orphan := find(t, s, "nightly-002")
	if orphan.Live || orphan.Outcome != "" || orphan.Recovery != nil {
		t.Fatalf("ownerless record = %+v", orphan)
	}
	again, got, err = s.AcceptAutomation(ctx, scheduled("nightly-002"))
	if err != nil || again != nil || !sameRecord(got, orphan) {
		t.Fatalf("resend after owner loss = %v, %+v, %v", again, got, err)
	}
	if after := find(t, s, "nightly-002"); after.Recovery != nil {
		t.Fatalf("a resend recorded recovery: %+v", after.Recovery)
	}
}

func TestConflictingReuseOfAnAutomationRequestIDIsRefused(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	accept(t, s, scheduled("nightly-001"))
	changes := map[string]func(*Automation){
		"workspace":   func(a *Automation) { a.Workspace = "/other" },
		"fingerprint": func(a *Automation) { a.Fingerprint = strings.Repeat("cd", 32) },
		"trigger":     func(a *Automation) { a.At = a.At.Add(time.Second) },
		"deadline":    func(a *Automation) { a.Deadline = a.Deadline.Add(time.Second) },
		"timeout":     func(a *Automation) { a.Timeout++ },
	}
	before := dumpAll(t, dir)
	for name, change := range changes {
		a := scheduled("nightly-001")
		change(&a)
		r, _, err := s.AcceptAutomation(ctx, a)
		if !errors.Is(err, ErrInvalid) || r != nil {
			t.Errorf("changed %s: %v, %v; want ErrInvalid", name, r, err)
		}
	}
	// Bindings are not inputs of the request: they are what the resend's
	// computer and user would be, which acceptance records once.
	a := scheduled("nightly-001")
	a.Computer, a.User = "host-b", "502"
	if r, _, err := s.AcceptAutomation(ctx, a); err != nil || r != nil {
		t.Errorf("resend with other bindings = %v, %v; want the original run", r, err)
	}
	if dumpAll(t, dir) != before || s.Failed() {
		t.Fatal("a refused reuse changed the store")
	}
}

func TestInspectShowsAnAutomationRunByPrefixWithoutWriting(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	s.newID = func() string { return "abcd" + strings.Repeat("0", idLen-4) }
	r, rec := accept(t, s, scheduled("nightly-001"))

	before := dumpAll(t, dir)
	got, err := s.InspectAutomation(ctx, "ABCD")
	must(t, err)
	if !sameRecord(got, rec) || !got.Live {
		t.Fatalf("InspectAutomation = %+v\nwant %+v", got, rec)
	}

	must(t, r.Close())
	got, err = s.InspectAutomation(ctx, r.RunID)
	must(t, err)
	if got.Live || got.Recovery != nil || got.Outcome != "" {
		t.Fatalf("ownerless run = %+v", got)
	}
	if dumpAll(t, dir) != before {
		t.Fatal("InspectAutomation wrote to the store")
	}
	if _, err := s.InspectAutomation(ctx, "abce"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("unknown prefix: %v", err)
	}
}

func TestARunPrefixSharedByBothKindsIsAmbiguous(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	p := begin(t, s, "", "hello", agentRun)
	must(t, p.Finish(ctx, "hi", "completed"))
	s.newID = func() string { return p.RunID[:4] + strings.Repeat("f", idLen-4) }
	if p.RunID[:4]+strings.Repeat("f", idLen-4) == p.RunID {
		t.Skip("random run ID collided with the fixture")
	}
	r, _ := accept(t, s, scheduled("nightly-001"))
	if _, err := s.InspectAutomation(ctx, p.RunID[:4]); !errors.Is(err, ErrRunAmbiguous) {
		t.Fatalf("shared prefix: %v, want ErrRunAmbiguous", err)
	}
	if _, err := s.InspectAutomation(ctx, p.RunID); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("full conversation run ID: %v, want ErrRunNotFound", err)
	}
	if got, err := s.InspectAutomation(ctx, r.RunID); err != nil || got.RunID != r.RunID {
		t.Fatalf("full automation run ID: %+v, %v", got, err)
	}
}

func TestAutomationRefusesARequestIDOfATurnOrSteering(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	o := opts(agentRun)
	o.ClientRequest = "turn-1"
	p, err := s.Begin(ctx, bind("/ws"), "", "hello", o)
	must(t, err)
	_, err = s.Steer(ctx, "/ws", p.RunID, "more", "steer-1")
	must(t, err)
	before := dumpAll(t, dir)

	for _, req := range []string{"turn-1", "steer-1"} {
		r, _, err := s.AcceptAutomation(ctx, scheduled(req))
		if !errors.Is(err, ErrRequestReused) || !errors.Is(err, ErrInvalid) || r != nil {
			t.Fatalf("automation reusing %s: %v, %v", req, r, err)
		}
	}
	if dumpAll(t, dir) != before || s.Failed() {
		t.Fatal("a refused request ID changed or failed the store")
	}
	closePending(t, p)
}

func code(c int) *int { return &c }

// clock makes s report t0, t0+1ns, ... for successive writes.
func clock(s *Store, t0 time.Time) {
	n := 0
	s.now = func() time.Time { n++; return t0.Add(time.Duration(n)) }
}

func TestJournalCommitsIntentStoppingAndSettlementOnce(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	clock(s, time.Date(2027, 1, 15, 1, 0, 0, 0, time.UTC))
	r, _ := accept(t, s, scheduled("nightly-001"))

	must(t, r.Intent(ctx))
	if err := r.Intent(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("second Intent: %v", err)
	}
	must(t, r.Stopping(ctx))
	first := find(t, s, "nightly-001")
	must(t, r.Stopping(ctx)) // repeating keeps the first time
	rec := find(t, s, "nightly-001")
	if !rec.StartedAt.Before(rec.IntentAt) || !rec.IntentAt.Before(rec.StoppingAt) || !rec.StoppingAt.Equal(first.StoppingAt) ||
		rec.State != "stopping" || rec.Outcome != "" {
		t.Fatalf("journal before settlement = %+v", rec)
	}

	must(t, r.Settle(ctx, "stopped", "", true, nil))
	rec = find(t, s, "nightly-001")
	if rec.Disposition != "stopped" || !rec.Launched || rec.Outcome != "cancelled" || rec.State != "cancelled" ||
		!rec.StoppingAt.Before(rec.FinishedAt) || rec.ExitCode != nil || rec.Live {
		t.Fatalf("settled = %+v", rec)
	}
	for name, write := range map[string]func() error{
		"Settle":   func() error { return r.Settle(ctx, "exited", "", true, code(0)) },
		"Intent":   func() error { return r.Intent(ctx) },
		"Stopping": func() error { return r.Stopping(ctx) },
	} {
		if err := write(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s after settlement: %v", name, err)
		}
	}
	if after := find(t, s, "nightly-001"); !sameRecord(after, rec) || s.Failed() {
		t.Fatalf("a refused write changed the record: %+v", after)
	}
}

func TestIntentIsRefusedAfterAcceptedCancellation(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	r, _ := accept(t, s, scheduled("nightly-001"))
	must(t, r.Stopping(ctx))
	if err := r.Intent(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Intent after Stopping: %v", err)
	}
	if rec := find(t, s, "nightly-001"); !rec.IntentAt.IsZero() || s.Failed() {
		t.Fatalf("record = %+v", rec)
	}
	must(t, r.Settle(ctx, "stopped", "", false, nil))
}

func TestSettlementMapsDispositionsToRunOutcomes(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	cases := []struct {
		disposition, reason string
		intent, launched    bool
		exit                *int
		want                string
	}{
		{"exited", "", true, true, code(0), "completed"},
		{"exited", "", true, true, code(3), "failed"},
		{"stopped", "", false, false, nil, "cancelled"},
		{"stopped", "", true, true, nil, "cancelled"},
		{"missed", "", false, false, nil, "failed"},
		{"missed", "", true, false, nil, "failed"},
		{"refused", "writer_slot_unavailable", false, false, nil, "failed"},
		{"not_started", "intent_not_committed", false, false, nil, "failed"},
		{"launch_failed", "", true, false, nil, "failed"},
		{"timeout", "", true, true, nil, "failed"},
		{"unknown", "", true, true, nil, "incomplete"},
	}
	for i, c := range cases {
		req := "map-" + string(rune('a'+i))
		r, _ := accept(t, s, scheduled(req))
		if c.intent {
			must(t, r.Intent(ctx))
		}
		if err := r.Settle(ctx, c.disposition, c.reason, c.launched, c.exit); err != nil {
			t.Fatalf("%s: %v", c.disposition, err)
		}
		rec := find(t, s, req)
		if rec.Outcome != c.want || rec.Disposition != c.disposition || rec.Reason != c.reason || rec.Launched != c.launched {
			t.Errorf("%s exit %v: %+v, want outcome %s", c.disposition, c.exit, rec, c.want)
		}
		if c.exit != nil && (rec.ExitCode == nil || *rec.ExitCode != *c.exit) {
			t.Errorf("%s: exit code %v, want %d", c.disposition, rec.ExitCode, *c.exit)
		}
	}
}

func TestSettlementRejectsInconsistentOutcomes(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	r, _ := accept(t, s, scheduled("nightly-001"))
	bad := map[string]func() error{
		"unknown disposition":    func() error { return r.Settle(ctx, "done", "", false, nil) },
		"exit without exited":    func() error { return r.Settle(ctx, "missed", "", false, code(0)) },
		"exited without code":    func() error { return r.Settle(ctx, "exited", "", true, nil) },
		"refused without reason": func() error { return r.Settle(ctx, "refused", "", false, nil) },
		"reason on missed":       func() error { return r.Settle(ctx, "missed", "binding_changed", false, nil) },
		"control in reason":      func() error { return r.Settle(ctx, "refused", "bad\nreason", false, nil) },
		"long reason":            func() error { return r.Settle(ctx, "refused", strings.Repeat("x", 257), false, nil) },
		"launched missed":        func() error { return r.Settle(ctx, "missed", "", true, nil) },
		"launch without intent":  func() error { return r.Settle(ctx, "stopped", "", true, nil) },
		"exit without intent":    func() error { return r.Settle(ctx, "exited", "", true, code(0)) },
		"unknown without intent": func() error { return r.Settle(ctx, "unknown", "", false, nil) },
	}
	before := dumpAll(t, dir)
	for name, settle := range bad {
		if err := settle(); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v, want ErrInvalid", name, err)
		}
	}
	if dumpAll(t, dir) != before || s.Failed() {
		t.Fatal("a rejected settlement changed or failed the store")
	}
}

func TestSettlementNeverRewritesARecoveryDecision(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	r, _ := accept(t, s, scheduled("nightly-001"))
	must(t, r.Intent(ctx))
	// Recorded behind the owner's back, as a store edited by hand would be.
	execAll(t, rawDB(t, dir), stmt{`UPDATE automation_runs SET recovery_disposition = 'interrupted',
		recovery_launch = 'unknown', recovery_decided_at = 1, recovery_instance_id = 'x' WHERE id = ?`, []any{r.RunID}})
	before := dumpAll(t, dir)
	if err := r.Settle(ctx, "exited", "", true, code(0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Settle over a recovery decision: %v", err)
	}
	if dumpAll(t, dir) != before {
		t.Fatal("Settle rewrote a decided run")
	}
}

func TestJournalWritesAfterCloseAreRefused(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	r, _ := accept(t, s, scheduled("nightly-001"))
	must(t, r.Close())
	must(t, r.Close())
	if err := r.Intent(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Intent after Close: %v", err)
	}
	if err := r.Settle(ctx, "missed", "", false, nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Settle after Close: %v", err)
	}
}

func TestOwnerLockIsHeldFromBeforeAcceptanceCommitsUntilClose(t *testing.T) {
	s := open(t, t.TempDir())
	var id string
	next := s.newID
	s.newID = func() string { id = next(); return id }
	var heldDuringCommit bool
	s.fault = func(op string) error {
		if op == "accept automation" {
			_, err := lockTry(s.root, automationLock(id))
			heldDuringCommit = errors.Is(err, ErrConflict)
		}
		return nil
	}
	r, _ := accept(t, s, scheduled("nightly-001"))
	if !heldDuringCommit {
		t.Fatal("the owner lock was not held while acceptance committed")
	}
	if _, err := lockTry(s.root, automationLock(r.RunID)); !errors.Is(err, ErrConflict) {
		t.Fatalf("lock after acceptance: %v, want held", err)
	}
	must(t, r.Close())
	l, err := lockTry(s.root, automationLock(r.RunID))
	must(t, err)
	must(t, l.Close())
}

// failCommit makes the commit of op fail.
func failCommit(s *Store, op string) {
	s.fault = func(o string) error {
		if o == op {
			return errors.New("injected commit failure")
		}
		return nil
	}
}

func recoverAutomations(t *testing.T, s *Store) []AutomationRecovery {
	t.Helper()
	recs, err := s.RecoverAutomations(context.Background())
	must(t, err)
	return recs
}

func TestFailedAcceptanceLeavesNoRunAndReleasesTheLock(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	var id string
	next := s.newID
	s.newID = func() string { id = next(); return id }
	failCommit(s, "accept automation")
	r, _, err := s.AcceptAutomation(ctx, scheduled("nightly-001"))
	if !errors.Is(err, ErrStorage) || r != nil || !s.Failed() {
		t.Fatalf("faulted acceptance = %v, %v (failed %v)", r, err, s.Failed())
	}
	l, err := lockTry(s.root, automationLock(id))
	must(t, err) // released
	must(t, l.Close())
	if _, _, err := s.AcceptAutomation(ctx, scheduled("nightly-002")); !errors.Is(err, ErrStorage) {
		t.Fatalf("acceptance on a failed store: %v", err)
	}

	fresh := open(t, dir)
	if _, ok, err := fresh.FindAutomation(ctx, "nightly-001"); ok || err != nil {
		t.Fatalf("faulted acceptance left a record: %v, %v", ok, err)
	}
	accept(t, fresh, scheduled("nightly-001")) // the request ID is still free
}

func TestFailedIntentCommitLaunchesNothingAndRecoversAsNotStarted(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	r, _ := accept(t, s, scheduled("nightly-001"))
	failCommit(s, "record launch intent")
	if err := r.Intent(ctx); !errors.Is(err, ErrStorage) {
		t.Fatalf("faulted Intent: %v", err)
	}
	// The failed store refuses settlement too; the run stays unfinished.
	if err := r.Settle(ctx, "not_started", "intent_not_committed", false, nil); !errors.Is(err, ErrStorage) {
		t.Fatalf("Settle on a failed store: %v", err)
	}
	must(t, r.Close())

	fresh := open(t, dir)
	recs := recoverAutomations(t, fresh)
	if len(recs) != 1 || recs[0].RunID != r.RunID || recs[0].Launch != "not_started" || recs[0].Disposition != "interrupted" {
		t.Fatalf("recovery = %+v", recs)
	}
}

func TestFailedSettlementRecoversAsUnknown(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	r, _ := accept(t, s, scheduled("nightly-001"))
	must(t, r.Intent(ctx))
	failCommit(s, "record automation outcome")
	if err := r.Settle(ctx, "exited", "", true, code(0)); !errors.Is(err, ErrStorage) {
		t.Fatalf("faulted Settle: %v", err)
	}
	if rec := find(t, s, "nightly-001"); rec.Outcome != "" || !rec.Live {
		t.Fatalf("after a failed settlement = %+v", rec)
	}
	must(t, r.Close())

	fresh := open(t, dir)
	recs := recoverAutomations(t, fresh)
	if len(recs) != 1 || recs[0].Launch != "unknown" || recs[0].Disposition != "interrupted" {
		t.Fatalf("recovery = %+v", recs)
	}
	rec := find(t, fresh, "nightly-001")
	if rec.Outcome != "" || rec.Disposition != "" || rec.Recovery == nil || rec.Recovery.Launch != "unknown" {
		t.Fatalf("recovered record = %+v", rec)
	}
}

func TestRecoveryDecidesOwnerlessRunsOnceAndLeavesOthersAlone(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	t0 := time.Date(2027, 1, 15, 1, 0, 0, 0, time.UTC)

	waiting, _ := accept(t, s, scheduled("waiting"))
	must(t, waiting.Close())
	launching, _ := accept(t, s, scheduled("launching"))
	must(t, launching.Intent(ctx))
	must(t, launching.Close())
	stopping, _ := accept(t, s, scheduled("stopping"))
	must(t, stopping.Stopping(ctx))
	must(t, stopping.Close())
	stoppingLaunched, _ := accept(t, s, scheduled("stopping-launched"))
	must(t, stoppingLaunched.Intent(ctx))
	must(t, stoppingLaunched.Stopping(ctx))
	must(t, stoppingLaunched.Close())
	settled, _ := accept(t, s, scheduled("settled"))
	must(t, settled.Settle(ctx, "missed", "", false, nil))
	must(t, settled.Close())
	live, _ := accept(t, s, scheduled("live"))

	// Inspection before recovery records nothing.
	before := dumpAll(t, dir)
	for _, req := range []string{"waiting", "launching", "stopping", "settled", "live"} {
		if rec := find(t, s, req); rec.Recovery != nil || rec.Live != (req == "live") {
			t.Fatalf("%s before recovery = %+v", req, rec)
		}
	}
	if dumpAll(t, dir) != before {
		t.Fatal("inspection wrote to the store")
	}

	fresh := open(t, dir)
	fresh.now = func() time.Time { return t0 }
	got := map[string]string{}
	for _, rec := range recoverAutomations(t, fresh) {
		if !rec.DecidedAt.Equal(t0) {
			t.Errorf("%s decided at %v", rec.RequestID, rec.DecidedAt)
		}
		got[rec.RequestID] = rec.Disposition + "/" + rec.Launch
	}
	want := map[string]string{
		"waiting": "interrupted/not_started", "launching": "interrupted/unknown",
		"stopping": "stopped/not_started", "stopping-launched": "stopped/unknown",
	}
	if len(got) != len(want) {
		t.Fatalf("recovered %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s recovered as %q, want %q", k, got[k], v)
		}
	}
	if rec := find(t, fresh, "settled"); rec.Outcome != "failed" || rec.Disposition != "missed" || rec.Recovery != nil {
		t.Fatalf("terminal run after recovery = %+v", rec)
	}
	if rec := find(t, fresh, "launching"); rec.Recovery == nil || rec.Outcome != "" || rec.Live {
		t.Fatalf("recovered run = %+v", rec)
	}

	after := dumpAll(t, dir)
	if again := recoverAutomations(t, fresh); len(again) != 0 {
		t.Fatalf("second recovery = %+v", again)
	}
	if dumpAll(t, dir) != after {
		t.Fatal("a second recovery changed the store")
	}

	// The live owner can still settle; recovery then finds nothing.
	must(t, live.Settle(ctx, "missed", "", false, nil))
	must(t, live.Close())
	if again := recoverAutomations(t, fresh); len(again) != 0 {
		t.Fatalf("recovery after the live owner settled = %+v", again)
	}
}

func TestAutomationRecordsHoldNoCommandOrOutput(t *testing.T) {
	s := open(t, t.TempDir())
	rows, err := s.db.QueryContext(t.Context(), "SELECT name FROM pragma_table_info('automation_runs') ORDER BY cid")
	must(t, err)
	defer func() { must(t, rows.Close()) }()
	var cols []string
	for rows.Next() {
		var c string
		must(t, rows.Scan(&c))
		cols = append(cols, c)
	}
	must(t, rows.Err())
	want := "id client_request_id workspace instance_id computer os_user fingerprint trigger_at deadline timeout_ns " +
		"state started_at intent_at stopping_at finished_at " +
		"outcome disposition reason launched exit_code recovery_disposition recovery_launch recovery_decided_at recovery_instance_id"
	if got := strings.Join(cols, " "); got != want {
		t.Fatalf("automation_runs columns:\n%s\nwant (no argv, command or output):\n%s", got, want)
	}
}

// The launch intent is the dispatch gate: it commits only while the stored
// record still carries the command fingerprint this owner accepted.
func TestIntentIsRefusedWhenTheStoredFingerprintNoLongerMatches(t *testing.T) {
	ctx := context.Background()
	s := open(t, t.TempDir())
	r, _ := accept(t, s, scheduled("nightly-001"))
	other := strings.Repeat("0", 64)
	if _, err := s.db.ExecContext(ctx, "UPDATE automation_runs SET fingerprint = ? WHERE id = ?", other, r.RunID); err != nil {
		t.Fatal(err)
	}
	if err := r.Intent(ctx); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Intent = %v, want a refusal", err)
	}
	if rec := find(t, s, "nightly-001"); !rec.IntentAt.IsZero() || rec.State != "waiting" || s.Failed() {
		t.Fatalf("a refused intent changed the record: %+v", rec)
	}
	must(t, r.Settle(ctx, "not_started", "intent_not_committed", false, nil))
}

// Request IDs are unique across turns, steering and automation runs in
// both directions: a turn or steering that reuses an automation run's
// request ID is refused as reused, writes nothing and leaves the store
// writable.
func TestTurnAndSteeringRefuseARequestIDOfAnAutomationRun(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := open(t, dir)
	accept(t, s, scheduled("auto-1"))
	done := begin(t, s, "", "hello", agentRun)
	must(t, done.Finish(ctx, "hi", "completed"))
	closePending(t, done)
	live := begin(t, s, "", "hello", agentRun)
	before := dumpAll(t, dir)

	o := opts(agentRun)
	o.ClientRequest = "auto-1"
	if p, err := s.Begin(ctx, bind("/ws"), "", "hello", o); !errors.Is(err, ErrRequestReused) || !errors.Is(err, ErrInvalid) || p != nil {
		t.Fatalf("new turn reusing an automation request ID: %v, %v", p, err)
	}
	if p, err := s.Begin(ctx, bind("/ws"), done.ID, "again", o); !errors.Is(err, ErrRequestReused) || p != nil {
		t.Fatalf("continuation reusing an automation request ID: %v, %v", p, err)
	}
	if _, err := s.Steer(ctx, "/ws", live.RunID, "more", "auto-1"); !errors.Is(err, ErrRequestReused) || !errors.Is(err, ErrInvalid) {
		t.Fatalf("steering reusing an automation request ID: %v", err)
	}
	if dumpAll(t, dir) != before || s.Failed() {
		t.Fatal("a refused request ID changed or failed the store")
	}
	// The refusals were not storage failures: the store still records.
	_, err := s.Steer(ctx, "/ws", live.RunID, "more", "steer-2")
	must(t, err)
	closePending(t, live)
}
