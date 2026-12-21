package history

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

const (
	briefMarker   = "BRIEF-MARKER-77"
	answerMarker  = "ANSWER-MARKER-78"
	partialMarker = "PARTIAL-MARKER-79"
)

var errPolicy = errors.New("the test policy refuses this")

func allowAll() *Policy {
	return &Policy{Admit: func(AdmissionFacts) error { return nil }, Spend: func(SpendFacts) error { return nil }}
}

// root begins an agent run as a delegation root with policy pol in workspace /ws.
func root(t *testing.T, s *Store, pol *Policy) *Pending {
	t.Helper()
	p, err := s.Begin(context.Background(), bind("/ws"), "", "root objective", Options{
		Tools: agentRun, ClientRequest: randomID(), Delegation: pol,
	})
	must(t, err)
	t.Cleanup(func() { closePending(t, p) })
	return p
}

// delegateCall records request n of p with one delegate call and its
// allowed intent, and returns the matching admission request.
func delegateCall(t *testing.T, p *Pending, n int, brief string, allow bool) ChildRequest {
	t.Helper()
	req := reply(t, p, n, ReplyRecord{Calls: []ReplyCall{call(0, "call_d", "delegate", `{}`)}})
	op := intent(t, p, req, "call_d", "delegate", "allowed", 0)
	return ChildRequest{RequestID: req, CallID: "call_d", OperationID: op, Brief: brief, AllowDelegation: allow}
}

// admit delegates through request n of p and returns the new child.
func admit(t *testing.T, p *Pending, n int, allow bool) Child {
	t.Helper()
	c, err := p.Delegate(context.Background(), delegateCall(t, p, n, briefMarker+" check the flags", allow))
	must(t, err)
	if c.Duplicate || c.Pending == nil {
		t.Fatalf("admission = %+v", c)
	}
	t.Cleanup(func() { closePending(t, c.Pending) })
	return c
}

func count(t *testing.T, dir, table string) int {
	t.Helper()
	var n int
	must(t, rawDB(t, dir).QueryRowContext(t.Context(), `SELECT count(*) FROM "`+table+`"`).Scan(&n))
	return n
}

func link(t *testing.T, s *Store, parent, child string) ChildLink {
	t.Helper()
	for _, l := range inspect(t, s, parent).Children {
		if l.RunID == child {
			return l
		}
	}
	t.Fatalf("run %s has no child %s", parent, child)
	return ChildLink{}
}

func TestDelegateRecordsChildAtomically(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p := root(t, s, allowAll())
	r := delegateCall(t, p, 1, briefMarker+" check the flags", false)
	before := count(t, dir, "runs")
	c, err := p.Delegate(ctx, r)
	must(t, err)
	t.Cleanup(func() { closePending(t, c.Pending) })
	if c.Depth != 1 || c.Duplicate || c.Pending.Depth != 1 || c.Pending.ParentRunID != p.RunID || !c.Pending.Tools || c.Pending.AllowsDelegation {
		t.Fatalf("child = %+v / %+v", c, c.Pending)
	}
	if n := count(t, dir, "runs"); n != before+1 {
		t.Fatalf("runs grew by %d", n-before)
	}
	sum := sha256.Sum256([]byte(r.Brief))
	var depth, rev int
	var sha, op, parentGrant, granter, via, mode, prompt string
	db := rawDB(t, dir)
	must(t, db.QueryRowContext(ctx, `SELECT depth, objective_rev, brief_sha256, operation_id, parent_grant_id FROM delegations WHERE child_run_id = ?`, c.RunID).
		Scan(&depth, &rev, &sha, &op, &parentGrant))
	must(t, db.QueryRowContext(ctx, `SELECT granter, via, mode FROM grants WHERE run_id = ?`, c.RunID).Scan(&granter, &via, &mode))
	must(t, db.QueryRowContext(ctx, `SELECT content FROM messages WHERE run_id = ? AND role = 'user'`, c.RunID).Scan(&prompt))
	if depth != 1 || rev != 0 || sha != hex.EncodeToString(sum[:]) || op != r.OperationID || parentGrant != p.storageRow {
		t.Fatalf("delegation row: depth %d rev %d sha %s op %s grant %s", depth, rev, sha, op, parentGrant)
	}
	if granter != noGrantGranter || via != "cli_flag" || mode != agentRunMode || prompt != r.Brief {
		t.Fatalf("grant %s/%s/%s, prompt %q", granter, via, mode, prompt)
	}
	turns := show(t, s, "/ws", c.ConversationID)
	if len(turns) != 1 || turns[0].Prompt != r.Brief || turns[0].Outcome != OutcomeUnfinished {
		t.Fatalf("child conversation = %+v", turns)
	}
	if live, err := s.live(c.ConversationID); err != nil || !live {
		t.Fatalf("child lock held = %t, %v", live, err)
	}
	// Another sweep leaves the live child alone.
	if recs, _ := recoverAll(t, s); len(recs) != 0 {
		t.Fatalf("recovered a live run: %+v", recs)
	}
}

func TestDelegateRecordsAndDeduplicatesChosenTarget(t *testing.T) {
	s := open(t, t.TempDir())
	p := root(t, s, allowAll())
	r := delegateCall(t, p, 1, briefMarker, true)
	r.Target = &ModelTarget{Upstream: "second", Model: "m2", Effort: "low"}
	c, err := p.Delegate(t.Context(), r)
	must(t, err)
	t.Cleanup(func() { closePending(t, c.Pending) })
	if rec := inspect(t, s, c.RunID); rec.Endpoint != bind("/ws").Endpoint || rec.Upstream != "second" || rec.Model != "m2" || rec.Effort != "low" {
		t.Errorf("child attribution = %s/%s/%s/%s", rec.Endpoint, rec.Upstream, rec.Model, rec.Effort)
	}
	inherited := admit(t, c.Pending, 1, false)
	if rec := inspect(t, s, inherited.RunID); rec.Upstream != "second" || rec.Model != "m2" || rec.Effort != "low" {
		t.Errorf("inherited target = %s/%s/%s", rec.Upstream, rec.Model, rec.Effort)
	}
	dup, err := p.Delegate(t.Context(), r)
	if err != nil || !dup.Duplicate || dup.RunID != c.RunID || dup.Pending != nil {
		t.Fatalf("same target replay = %+v, %v", dup, err)
	}
	for _, changed := range []*ModelTarget{nil, {Upstream: "another", Model: "m2", Effort: "low"}, {Upstream: "second", Model: "another", Effort: "low"}, {Upstream: "second", Model: "m2", Effort: "high"}} {
		r.Target = changed
		if got, err := p.Delegate(t.Context(), r); !errors.Is(err, ErrInvalid) || got != (Child{}) {
			t.Errorf("changed target replay %+v = %+v, %v", changed, got, err)
		}
	}
	if children := inspect(t, s, p.RunID).Children; len(children) != 1 || children[0].RunID != c.RunID {
		t.Errorf("children after replays = %+v", children)
	}
}

func TestPolicyRefusalRecordsNothing(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	pol := allowAll()
	pol.Admit = func(AdmissionFacts) error { return errPolicy }
	p := root(t, s, pol)
	r := delegateCall(t, p, 1, briefMarker, false)
	before := dumpAll(t, dir)
	_, err := p.Delegate(context.Background(), r)
	if !errors.Is(err, ErrRefused) || !errors.Is(err, errPolicy) || err.Error() != "delegation refused: "+errPolicy.Error() {
		t.Fatalf("refusal = %v", err)
	}
	if s.Failed() || dumpAll(t, dir) != before || count(t, dir, "delegations") != 0 {
		t.Fatalf("refusal wrote (failed %t)", s.Failed())
	}
	// The store still records.
	if _, err := p.Delegate(context.Background(), ChildRequest{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid request: %v", err)
	}
	must(t, p.Finish(context.Background(), "", "completed"))
}

func TestFailedAdmissionCommitRecordsNothing(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	p := root(t, s, allowAll())
	r := delegateCall(t, p, 1, briefMarker, false)
	before := dumpAll(t, dir)
	s.fault = func(op string) error {
		if op == "admit delegation" {
			return errors.New("injected")
		}
		return nil
	}
	if _, err := p.Delegate(context.Background(), r); !errors.Is(err, ErrStorage) || !s.Failed() {
		t.Fatalf("Delegate = %v (failed %t)", err, s.Failed())
	}
	if dumpAll(t, dir) != before {
		t.Fatal("a failed admission commit left rows")
	}
}

func TestAdmissionLifecycleRefusals(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		// prepare returns the parent to delegate from, after making it
		// refuse admission; its request 2 holds the delegate call.
		prepare func(t *testing.T, s *Store) (*Pending, ChildRequest)
		want    string
	}{
		{"parent cancelled", func(t *testing.T, s *Store) (*Pending, ChildRequest) {
			t.Helper()
			p := root(t, s, allowAll())
			r := delegateCall(t, p, 1, briefMarker, false)
			must(t, p.Cancel(ctx))
			return p, r
		}, "the parent run is stopping"},
		{"grandparent cancelled", func(t *testing.T, s *Store) (*Pending, ChildRequest) {
			t.Helper()
			p := root(t, s, allowAll())
			c := admit(t, p, 1, true)
			r := delegateCall(t, c.Pending, 1, briefMarker, false)
			must(t, p.Cancel(ctx))
			return c.Pending, r
		}, "an ancestor run is stopping"},
		{"parent finishing", func(t *testing.T, s *Store) (*Pending, ChildRequest) {
			t.Helper()
			p := root(t, s, allowAll())
			r := delegateCall(t, p, 1, briefMarker, false)
			if c, err := p.CloseVerdict(ctx, false); err != nil || !c.Closed {
				t.Fatalf("CloseVerdict = %+v, %v", c, err)
			}
			return p, r
		}, "the parent run is finishing"},
		{"parent ended", func(t *testing.T, s *Store) (*Pending, ChildRequest) {
			t.Helper()
			p := root(t, s, allowAll())
			r := delegateCall(t, p, 1, briefMarker, false)
			must(t, p.Finish(ctx, "", "failed"))
			return p, r
		}, "the parent run has ended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s := open(t, dir)
			p, r := tc.prepare(t, s)
			before := dumpAll(t, dir)
			_, err := p.Delegate(ctx, r)
			if !errors.Is(err, ErrRefused) || err.Error() != "delegation refused: "+tc.want || s.Failed() {
				t.Fatalf("Delegate = %v (failed %t)", err, s.Failed())
			}
			if dumpAll(t, dir) != before {
				t.Fatal("a refused admission wrote")
			}
		})
	}

	// A completed, draining ancestor still admits.
	s := open(t, t.TempDir())
	p := root(t, s, allowAll())
	c := admit(t, p, 1, true)
	must(t, p.Finish(ctx, "done", "completed"))
	if g := admit(t, c.Pending, 1, false); g.Depth != 2 {
		t.Fatalf("grandchild = %+v", g)
	}
}

func TestAdmissionFactsAcrossNesting(t *testing.T) {
	s := open(t, t.TempDir())
	var seen []AdmissionFacts
	pol := allowAll()
	pol.Admit = func(f AdmissionFacts) error {
		seen = append(seen, f)
		if !f.ParentAllowsDelegation {
			return errPolicy
		}
		return nil
	}
	p := root(t, s, pol)
	child := admit(t, p, 1, true)
	grand := admit(t, child.Pending, 1, false)
	second := admit(t, p, 2, false)
	if grand.Pending.Depth != 2 || grand.Pending.AllowsDelegation || second.Depth != 1 || !child.Pending.AllowsDelegation || !p.AllowsDelegation {
		t.Fatalf("positions: child %+v grand %+v second %+v", child.Pending, grand.Pending, second)
	}
	_, err := grand.Pending.Delegate(context.Background(), delegateCall(t, grand.Pending, 1, briefMarker, false))
	if !errors.Is(err, errPolicy) {
		t.Fatalf("grandchild delegation: %v", err)
	}
	brief := briefMarker + " check the flags"
	want := []AdmissionFacts{
		{ParentDepth: 0, ParentAllowsDelegation: true, AllowDelegation: true, TreeRequests: 1},
		{ParentDepth: 1, ParentAllowsDelegation: true, TreeActive: 1, TreeChildren: 1, TreeRequests: 2},
		{ParentDepth: 0, ParentAllowsDelegation: true, TreeActive: 2, TreeChildren: 2, TreeRequests: 3},
		{ParentDepth: 2, ParentAllowsDelegation: false, TreeActive: 3, TreeChildren: 3, TreeRequests: 4},
	}
	for i := range want {
		want[i].Brief, want[i].BriefBytes = brief, len(brief)
	}
	want[3].Brief, want[3].BriefBytes = briefMarker, len(briefMarker)
	if !slices.Equal(seen, want) {
		t.Fatalf("facts:\n got %+v\nwant %+v", seen, want)
	}
}

func TestSpendRefusalRecordsNothing(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	var seen []SpendFacts
	pol := allowAll()
	pol.Spend = func(f SpendFacts) error {
		seen = append(seen, f)
		if f.TreeRequests >= 3 {
			return errPolicy
		}
		return nil
	}
	p := root(t, s, pol)
	c := admit(t, p, 1, false) // tree request 1
	reply(t, c.Pending, 1, ReplyRecord{Text: "partial"})
	reply(t, p, 2, ReplyRecord{Text: "working"}) // tree request 3
	before := dumpAll(t, dir)
	err := c.Pending.BeginRequest(ctx, randomID(), 2)
	if !errors.Is(err, ErrLimit) || !errors.Is(err, errPolicy) || s.Failed() || dumpAll(t, dir) != before {
		t.Fatalf("refused request: %v (failed %t)", err, s.Failed())
	}
	want := []SpendFacts{
		{Depth: 0, TreeLive: 1},
		{Depth: 1, TreeLive: 2, TreeRequests: 1},
		{Depth: 0, TreeLive: 2, TreeRequests: 2},
		{Depth: 1, TreeLive: 2, TreeRequests: 3},
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("spend facts:\n got %+v\nwant %+v", seen, want)
	}
	// The store still records: the child's failure and its notice.
	must(t, c.Pending.FinishNotice(ctx, "", "failed", "limit: the delegation tree reached a shared limit"))
	if l := link(t, s, p.RunID, c.RunID); l.Outcome != "failed" || l.Notice != NoticePending {
		t.Fatalf("link = %+v", l)
	}
	// A run outside a tree is never asked.
	plain := begin(t, s, "", "plain", textRun)
	reply(t, plain, 1, ReplyRecord{Text: "x"})
	if len(seen) != 4 {
		t.Fatalf("spend asked for a run outside the tree")
	}
}

func TestFinishNoticeAndDelivery(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p := root(t, s, allowAll())
	c := admit(t, p, 1, false)
	must(t, c.Pending.FinishNotice(ctx, answerMarker+" ok", "completed", ""))
	notices, err := p.PendingNotices(ctx)
	must(t, err)
	if len(notices) != 1 || notices[0] != (Notice{ChildRunID: c.RunID, CallID: "call_d", Outcome: "completed", Summary: answerMarker + " ok"}) {
		t.Fatalf("notices = %+v", notices)
	}
	if _, found, lookupErr := p.DeliveredNotice(ctx, c.RunID); found || lookupErr != nil {
		t.Fatalf("undelivered notice retrievable: %t %v", found, lookupErr)
	}
	req := randomID()
	must(t, p.BeginRequestWith(ctx, req, 2, nil, []string{c.RunID}))
	if err = p.BeginRequestWith(ctx, randomID(), 3, nil, []string{c.RunID}); !errors.Is(err, ErrInvalid) || s.Failed() {
		t.Fatalf("second delivery: %v (failed %t)", err, s.Failed())
	}
	if notices, err = p.PendingNotices(ctx); err != nil || len(notices) != 0 {
		t.Fatalf("pending after delivery = %+v, %v", notices, err)
	}
	got, ok, err := p.DeliveredNotice(ctx, c.RunID)
	if err != nil || !ok || got.Summary != answerMarker+" ok" {
		t.Fatalf("DeliveredNotice = %+v %t %v", got, ok, err)
	}
	for _, id := range []string{randomID(), "nonsense", p.RunID} {
		if _, ok, err = p.DeliveredNotice(ctx, id); ok || err != nil {
			t.Fatalf("DeliveredNotice(%s) = %t %v", id, ok, err)
		}
	}
	if l := link(t, s, p.RunID, c.RunID); l.Notice != NoticeDelivered || l.DeliveredRequest != req || l.Outcome != "completed" {
		t.Fatalf("link = %+v", l)
	}

	// A long answer is cut on a rune boundary with the marker.
	long := admit(t, p, 4, false)
	must(t, long.Pending.FinishNotice(ctx, strings.Repeat("é", 5000), "completed", ""))
	notices, err = p.PendingNotices(ctx)
	must(t, err)
	sum := notices[0].Summary
	if len(sum) > MaxNoticeBytes || len(sum) < MaxNoticeBytes-1 || !strings.HasSuffix(sum, noticeCut) || !utf8.ValidString(sum) {
		t.Fatalf("capped summary: %d bytes, suffix %q", len(sum), sum[len(sum)-60:])
	}
	if n := count(t, dir, "delegation_notices"); n != 2 {
		t.Fatalf("notices = %d", n)
	}
}

func TestFailedAndCancelledNoticesCarryNoPartialText(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := root(t, s, allowAll())
	failed := admit(t, p, 1, false)
	cancelled := admit(t, p, 2, false)
	incomplete := admit(t, p, 3, false)
	must(t, failed.Pending.FinishNotice(ctx, partialMarker, "failed", "upstream: the provider returned an error"))
	must(t, cancelled.Pending.FinishNotice(ctx, partialMarker, "cancelled", ""))
	must(t, incomplete.Pending.Finish(ctx, partialMarker, "incomplete"))
	notices, err := p.PendingNotices(ctx)
	must(t, err)
	want := map[string]string{
		failed.RunID:     "The delegated run ended with outcome=failed: upstream: the provider returned an error",
		cancelled.RunID:  "The delegated run ended with outcome=cancelled.",
		incomplete.RunID: "The delegated run ended with outcome=incomplete.",
	}
	if len(notices) != 3 {
		t.Fatalf("notices = %+v", notices)
	}
	for _, n := range notices {
		if n.Summary != want[n.ChildRunID] || strings.Contains(n.Summary, partialMarker) {
			t.Errorf("notice %s = %q", n.Outcome, n.Summary)
		}
	}
}

func TestCloseVerdictYieldsForUnsettledChild(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := root(t, s, allowAll())
	c := admit(t, p, 1, false)
	v, err := p.CloseVerdict(ctx, false)
	must(t, err)
	if v.Outstanding != 1 || v.Closed || len(v.Notices) != 0 || len(v.Steering) != 0 {
		t.Fatalf("with a working child: %+v", v)
	}
	// Steering takes precedence, and the yield keeps the run steerable.
	st := steer(t, s, p, "focus")
	if v, err = p.CloseVerdict(ctx, false); err != nil || ids(v.Steering) != st.ID || v.Closed {
		t.Fatalf("with steering: %+v, %v", v, err)
	}
	must(t, p.BeginRequest(ctx, randomID(), 2, st.ID))
	must(t, c.Pending.FinishNotice(ctx, "ok", "completed", ""))
	v, err = p.CloseVerdict(ctx, false)
	must(t, err)
	if len(v.Notices) != 1 || v.Notices[0].ChildRunID != c.RunID || !v.Notices[0].Superseded || v.Closed {
		t.Fatalf("with a notice: %+v", v)
	}
	must(t, p.BeginRequestWith(ctx, randomID(), 3, nil, []string{c.RunID}))
	if v, err = p.CloseVerdict(ctx, false); err != nil || !v.Closed || v.Outstanding != 0 {
		t.Fatalf("after delivery: %+v, %v", v, err)
	}

	// force closes despite working children.
	q := root(t, s, allowAll())
	admit(t, q, 1, false)
	if v, err = q.CloseVerdict(ctx, true); err != nil || !v.Closed || v.Outstanding != 1 {
		t.Fatalf("forced: %+v, %v", v, err)
	}
	// CloseAcceptance keeps its meaning for runs without children.
	plain := begin(t, s, "", "plain", textRun)
	if pending, err := plain.CloseAcceptance(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("CloseAcceptance = %+v, %v", pending, err)
	}
	if _, err := s.Steer(ctx, "/ws", plain.RunID, "late", randomID()); !errors.Is(err, ErrFinishing) {
		t.Fatalf("steer after CloseAcceptance: %v", err)
	}
}

func TestCloseVerdictSerializesWithChildFinish(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	for i := range 200 {
		p := root(t, s, allowAll())
		c := admit(t, p, 1, false)
		var v Closing
		var closeErr, finishErr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); v, closeErr = p.CloseVerdict(ctx, false) }()
		go func() { defer wg.Done(); finishErr = c.Pending.FinishNotice(ctx, "ok", "completed", "") }()
		wg.Wait()
		must(t, closeErr)
		must(t, finishErr)
		yielded := v.Outstanding == 1 && len(v.Notices) == 0
		notified := len(v.Notices) == 1 && v.Notices[0].ChildRunID == c.RunID
		if v.Closed || yielded == notified {
			t.Fatalf("iteration %d: verdict %+v", i, v)
		}
		closePending(t, c.Pending)
		closePending(t, p)
	}
}

func TestDelegateReplayIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p := root(t, s, allowAll())
	r := delegateCall(t, p, 1, briefMarker, false)
	first, err := p.Delegate(ctx, r)
	must(t, err)
	t.Cleanup(func() { closePending(t, first.Pending) })
	check := func(when string) {
		t.Helper()
		before := dumpAll(t, dir)
		again, err := p.Delegate(ctx, r)
		if err != nil || !again.Duplicate || again.Pending != nil || again.RunID != first.RunID || again.ConversationID != first.ConversationID || again.Depth != 1 {
			t.Fatalf("%s: replay = %+v, %v", when, again, err)
		}
		for _, other := range []ChildRequest{
			{RequestID: r.RequestID, CallID: r.CallID, OperationID: r.OperationID, Brief: "other"},
			{RequestID: r.RequestID, CallID: r.CallID, OperationID: r.OperationID, Brief: r.Brief, AllowDelegation: true},
		} {
			if _, err := p.Delegate(ctx, other); !errors.Is(err, ErrInvalid) || s.Failed() {
				t.Fatalf("%s: conflicting replay = %v (failed %t)", when, err, s.Failed())
			}
		}
		if dumpAll(t, dir) != before || count(t, dir, "delegations") != 1 {
			t.Fatalf("%s: a replay wrote", when)
		}
	}
	check("while the child works")
	must(t, first.Pending.FinishNotice(ctx, "ok", "completed", ""))
	check("after the child finished")
	must(t, p.Finish(ctx, "", "completed"))
	check("after the parent finished")
}

func TestChildRecoveryRecordsOneNotice(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p := root(t, s, allowAll())
	dead := admit(t, p, 1, false)
	stopped := admit(t, p, 2, false)
	live := admit(t, p, 3, false)
	reply(t, dead.Pending, 1, ReplyRecord{Text: partialMarker})
	must(t, stopped.Pending.Cancel(ctx))
	abandon(t, dead.Pending)
	abandon(t, stopped.Pending)

	recs, fails := recoverAll(t, s)
	if len(fails) != 0 || len(recs) != 2 {
		t.Fatalf("recovered %+v, %+v", recs, fails)
	}
	notices, err := p.PendingNotices(ctx)
	must(t, err)
	got := map[string]Notice{}
	for _, n := range notices {
		got[n.ChildRunID] = n
	}
	if len(notices) != 2 || got[dead.RunID].Outcome != "interrupted" || got[stopped.RunID].Outcome != "stopped" {
		t.Fatalf("notices = %+v", notices)
	}
	if s := got[dead.RunID].Summary; strings.Contains(s, partialMarker) || !strings.Contains(s, "Nothing was replayed") {
		t.Fatalf("recovery summary = %q", s)
	}
	if rec := inspect(t, s, live.RunID); !rec.Live || rec.Recovery != nil {
		t.Fatalf("live child = %+v", rec)
	}
	before := dumpAll(t, dir)
	if recs, _ = recoverAll(t, s); len(recs) != 0 || dumpAll(t, dir) != before || count(t, dir, "delegation_notices") != 2 {
		t.Fatalf("second recovery recorded %+v", recs)
	}
	// Continuing the dead child's conversation adds no notice either.
	cont := begin(t, s, dead.ConversationID, "again", textRun)
	must(t, cont.Finish(ctx, "x", "completed"))
	if count(t, dir, "delegation_notices") != 2 {
		t.Fatal("a continuation of a child recorded a notice")
	}
}

func TestDeliverySurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	s := open(t, dir)
	p := root(t, s, allowAll())
	delivered := admit(t, p, 1, false)
	kept := admit(t, p, 2, false)
	must(t, delivered.Pending.FinishNotice(ctx, "first", "completed", ""))
	req := randomID()
	must(t, p.BeginRequestWith(ctx, req, 3, nil, []string{delivered.RunID}))
	must(t, kept.Pending.FinishNotice(ctx, "second", "completed", ""))
	// The owner dies before delivering the second notice.
	for _, pending := range []*Pending{delivered.Pending, kept.Pending, p} {
		closePending(t, pending)
	}
	closeStore(t, s)

	s = open(t, dir)
	if l := link(t, s, p.RunID, delivered.RunID); l.Notice != NoticeDelivered || l.DeliveredRequest != req {
		t.Fatalf("delivered link after reopen = %+v", l)
	}
	if l := link(t, s, p.RunID, kept.RunID); l.Notice != NoticePending {
		t.Fatalf("kept link after reopen = %+v", l)
	}
	recoverAll(t, s)
	closeStore(t, s)
	s = open(t, dir)
	if l := link(t, s, p.RunID, kept.RunID); l.Notice != NoticeUndelivered || l.DeliveredRequest != "" {
		t.Fatalf("kept link after recovery = %+v", l)
	}
	if l := link(t, s, p.RunID, delivered.RunID); l.Notice != NoticeDelivered || l.DeliveredRequest != req {
		t.Fatalf("delivered link after recovery = %+v", l)
	}
	if n := count(t, dir, "delegation_notices"); n != 2 {
		t.Fatalf("notices = %d", n)
	}
}

func TestSupersededIsStoredAtDelivery(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := root(t, s, allowAll())
	before := admit(t, p, 1, false)
	st := steer(t, s, p, "revised objective")
	must(t, before.Pending.FinishNotice(ctx, "ok", "completed", ""))
	// Delivered together: the steering goes first, so the notice is stale.
	if n, err := p.PendingNotices(ctx); err != nil || len(n) != 1 || n[0].Superseded {
		t.Fatalf("before the steering is delivered: %+v, %v", n, err)
	}
	must(t, p.BeginRequestWith(ctx, randomID(), 2, []string{st.ID}, []string{before.RunID}))
	if l := link(t, s, p.RunID, before.RunID); !l.Superseded || l.ObjectiveRev != 0 {
		t.Fatalf("stale link = %+v", l)
	}
	if n, ok, err := p.DeliveredNotice(ctx, before.RunID); err != nil || !ok || !n.Superseded {
		t.Fatalf("stale notice = %+v %t %v", n, ok, err)
	}
	after := admit(t, p, 3, false)
	must(t, after.Pending.FinishNotice(ctx, "ok", "completed", ""))
	must(t, p.BeginRequestWith(ctx, randomID(), 4, nil, []string{after.RunID}))
	if l := link(t, s, p.RunID, after.RunID); l.Superseded || l.ObjectiveRev != 1 {
		t.Fatalf("fresh link = %+v", l)
	}
}

func TestTerminalParentNoticeIsUndelivered(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := root(t, s, allowAll())
	c := admit(t, p, 1, false)
	must(t, p.Finish(ctx, "done", "completed"))
	must(t, c.Pending.FinishNotice(ctx, "late", "completed", ""))
	if l := link(t, s, p.RunID, c.RunID); l.Notice != NoticeUndelivered || l.Outcome != "completed" {
		t.Fatalf("link = %+v", l)
	}
	if rec := inspect(t, s, p.RunID); rec.Outcome != "completed" || rec.State != "completed" {
		t.Fatalf("parent reactivated: %+v", rec)
	}
	if err := p.BeginRequestWith(ctx, randomID(), 2, nil, []string{c.RunID}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("delivery to an ended parent: %v", err)
	}

	// A recovered parent: never pending, and the verdict of a later
	// owner cannot see it either.
	q := root(t, s, allowAll())
	orphan := admit(t, q, 1, false)
	abandon(t, q)
	recoverAll(t, s)
	must(t, orphan.Pending.FinishNotice(ctx, "late", "completed", ""))
	if l := link(t, s, q.RunID, orphan.RunID); l.Notice != NoticeUndelivered {
		t.Fatalf("recovered parent link = %+v", l)
	}
	if notices, err := pendingNotices(ctx, s.q, q.RunID); err != nil || len(notices) != 0 {
		t.Fatalf("pending for a recovered parent = %+v, %v", notices, err)
	}
}

// TestTurnsCarryChildNotices: a conversation's turns hold each run's
// child notices with text: a delivered one with its request and the
// superseded flag stored at delivery, one recorded after the parent ended
// as undelivered and superseded as of the parent's delivered steering, and
// none for a child that has not settled. Reading changes nothing.
func TestTurnsCarryChildNotices(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p := root(t, s, allowAll())
	delivered := admit(t, p, 1, false)
	late := admit(t, p, 2, false)
	admit(t, p, 3, false) // still working: no notice
	must(t, delivered.Pending.FinishNotice(ctx, answerMarker+" first", "completed", ""))
	req := randomID()
	must(t, p.BeginRequestWith(ctx, req, 4, nil, []string{delivered.RunID}))
	st := steer(t, s, p, "revised objective")
	must(t, p.BeginRequest(ctx, randomID(), 5, st.ID))
	must(t, p.Finish(ctx, "done", "completed"))
	must(t, late.Pending.FinishNotice(ctx, "", "failed", "upstream: the provider returned an error"))

	before := dumpAll(t, dir)
	turns := show(t, s, "/ws", p.ID)
	if dumpAll(t, dir) != before {
		t.Fatal("reading turns wrote")
	}
	if len(turns) != 1 {
		t.Fatalf("turns = %+v", turns)
	}
	want := []TurnNotice{
		{Notice: Notice{ChildRunID: delivered.RunID, CallID: "call_d", Outcome: "completed", Summary: answerMarker + " first"}, State: NoticeDelivered, RequestID: req},
		{
			Notice: Notice{
				ChildRunID: late.RunID, CallID: "call_d", Outcome: "failed", Superseded: true,
				Summary: "The delegated run ended with outcome=failed: upstream: the provider returned an error",
			},
			State: NoticeUndelivered,
		},
	}
	if !slices.Equal(turns[0].Notices, want) {
		t.Fatalf("notices = %+v\nwant %+v", turns[0].Notices, want)
	}
}

func TestStopSubtree(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p := root(t, s, allowAll())
	child := admit(t, p, 1, true)
	grand := admit(t, child.Pending, 1, false)
	done := admit(t, p, 2, false)
	must(t, done.Pending.FinishNotice(ctx, "ok", "completed", ""))
	must(t, p.Finish(ctx, "done", "completed")) // a drain: the root has ended

	want := []string{child.RunID, grand.RunID}
	slices.Sort(want)
	stopped, err := s.StopSubtree(ctx, p.RunID)
	if err != nil || !slices.Equal(stopped, want) {
		t.Fatalf("StopSubtree = %v, %v; want %v", stopped, err, want)
	}
	snapshot := dumpTables(t, dir, "work_runs")
	if again, againErr := s.StopSubtree(ctx, p.RunID); againErr != nil || !slices.Equal(again, want) || dumpTables(t, dir, "work_runs") != snapshot {
		t.Fatalf("second StopSubtree = %v, %v", again, againErr)
	}
	for _, id := range want {
		if rec := inspect(t, s, id); !rec.CancelAccepted || rec.State != "stopping" {
			t.Fatalf("stopped run = %+v", rec)
		}
	}
	for _, id := range []string{p.RunID, done.RunID} {
		if rec := inspect(t, s, id); rec.CancelAccepted || rec.State != "completed" {
			t.Fatalf("terminal run touched: %+v", rec)
		}
	}
	// The stopped child admits nothing more.
	if _, err = child.Pending.Delegate(ctx, delegateCall(t, child.Pending, 2, briefMarker, false)); !errors.Is(err, ErrRefused) {
		t.Fatalf("admission under a stopped run: %v", err)
	}
	must(t, child.Pending.FinishNotice(ctx, "", "cancelled", ""))
	if stopped, err = s.StopSubtree(ctx, p.RunID); err != nil || !slices.Equal(stopped, []string{grand.RunID}) {
		t.Fatalf("after the child ended: %v, %v", stopped, err)
	}
	if stopped, err = s.StopSubtree(ctx, grand.RunID); err != nil || len(stopped) != 0 {
		t.Fatalf("a leaf: %v, %v", stopped, err)
	}
}

func TestInspectDelegationLinksAndAudit(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := root(t, s, allowAll())
	c := admit(t, p, 1, true)
	r := inspect(t, s, p.RunID)
	if r.Initiator != "user" || !r.Tools || r.LegacyGrant != nil || r.DelegatedBy != "" || r.Depth != 0 {
		t.Fatalf("root record = %+v", r)
	}
	ops := r.Entries[len(r.Entries)-1].Operation
	want := ChildLink{
		RunID: c.RunID, RequestID: ops.RequestID, CallID: "call_d", Outcome: OutcomeUnfinished,
		Notice: NoticeNone, Depth: 1, AllowDelegation: true,
	}
	if len(r.Children) != 1 || r.Children[0] != want {
		t.Fatalf("root children = %+v", r.Children)
	}
	cr := inspect(t, s, c.RunID)
	if cr.DelegatedBy != p.RunID || cr.Depth != 1 || !cr.AllowDelegation || cr.Initiator != "delegation" ||
		!cr.Tools || cr.LegacyGrant != nil || cr.SideOf != "" || cr.FollowsRunID != "" || !cr.Live {
		t.Fatalf("child record = %+v", cr)
	}
	must(t, c.Pending.FinishNotice(ctx, answerMarker, "completed", ""))
	if l := link(t, s, p.RunID, c.RunID); l.Outcome != "completed" || l.Notice != NoticePending {
		t.Fatalf("settled link = %+v", l)
	}
}

// TestDelegationKeepsPayloadsOutOfRecordsAndErrors checks that work history
// and every error of the delegation paths hold neither brief nor result.
func TestDelegationKeepsPayloadsOutOfRecordsAndErrors(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	pol := allowAll()
	pol.Spend = func(f SpendFacts) error {
		if f.Depth == 1 {
			return errPolicy
		}
		return nil
	}
	p := root(t, s, pol)
	c := admit(t, p, 1, false)
	var errs []error
	errs = append(errs, c.Pending.BeginRequest(ctx, randomID(), 1))
	r := delegateCall(t, p, 2, briefMarker+" second", false)
	c2, err := p.Delegate(ctx, r)
	must(t, err)
	t.Cleanup(func() { closePending(t, c2.Pending) })
	r.Brief = answerMarker
	_, err = p.Delegate(ctx, r)
	errs = append(errs, err)
	must(t, c.Pending.FinishNotice(ctx, answerMarker, "completed", ""))
	must(t, c2.Pending.FinishNotice(ctx, partialMarker, "failed", "upstream: error"))
	errs = append(errs, p.BeginRequestWith(ctx, randomID(), 3, nil, []string{c.RunID, c.RunID}))
	must(t, p.Finish(ctx, "", "completed"))
	_, err = p.Delegate(ctx, r)
	errs = append(errs, err)
	for _, err := range errs {
		if err == nil {
			t.Fatal("expected an error")
		}
		for _, m := range []string{briefMarker, answerMarker, partialMarker} {
			if strings.Contains(err.Error(), m) {
				t.Errorf("error %q holds a payload", err)
			}
		}
	}
	for _, id := range []string{p.RunID, c.RunID, c2.RunID} {
		rendered := fmt.Sprintf("%+v", inspect(t, s, id))
		for _, m := range []string{briefMarker, answerMarker, partialMarker} {
			if strings.Contains(rendered, m) {
				t.Errorf("Inspect(%s) holds %s", id, m)
			}
		}
	}
	// Operational tables hold no payloads either.
	ops := dumpTables(t, dir, "work_runs", "grants", "model_requests", "operations", "delegations", "recoveries")
	for _, m := range []string{briefMarker, answerMarker, partialMarker} {
		if strings.Contains(ops, m) {
			t.Errorf("operational tables hold %s", m)
		}
	}
}

func TestVersionFiveStoreMigratesAndKeepsRuns(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	old, err := openWith(ctx, dir, migrations[:5])
	must(t, err)
	conv, run, grant := strings.Repeat("c", idLen), strings.Repeat("1", idLen), strings.Repeat("3", idLen)
	execAll(t, old.db,
		stmt{"INSERT INTO conversations VALUES (?, '/ws', ?, 'openai', 'm1', 1, 1, 1)", []any{conv, bind("/ws").Endpoint}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome) VALUES (?, ?, 1, 1, 3, 'completed')", []any{run, conv}},
		stmt{"INSERT INTO messages VALUES (?, 1, ?, 'user', 'task', 1)", []any{conv, run}},
		stmt{"INSERT INTO messages VALUES (?, 2, ?, 'assistant', 'done', 3)", []any{conv, run}},
		stmt{`INSERT INTO work_runs (run_id, agent_id, instance_id, computer, initiator, instruction_seq, provider, state, next_seq, client_request_id, closing_at)
VALUES (?, 'agent', 'inst', 'local', 'user', 1, 'soma', 'completed', 2, 'req-1', 2)`, []any{run}},
		stmt{"INSERT INTO grants VALUES (?, ?, 1, 'read_only', 'workspace', '/ws', 1, 'bob', 'cli_flag', 'run', 1)", []any{grant, run}},
	)
	closeStore(t, old)
	tables := []string{"conversations", "runs", "messages", "work_runs", "grants"}
	dump := columnDump(t, dir, tables...)
	before := dump()

	s := open(t, dir)
	if v := rawVersion(t, dir); v != len(migrations) || v != latestVersion {
		t.Fatalf("version = %d", v)
	}
	if after := dump(); after != before {
		t.Fatalf("migration changed data:\nbefore %s\nafter  %s", before, after)
	}
	rec := inspect(t, s, run)
	if rec.Outcome != "completed" || rec.Initiator != "user" || rec.Tools != true || rec.LegacyGrant == nil ||
		rec.LegacyGrant.Mode != "read_only" || rec.LegacyGrant.Via != "cli_flag" || rec.DelegatedBy != "" || len(rec.Children) != 0 {
		t.Fatalf("migrated run = %+v", rec)
	}
	p := begin(t, s, conv, "continue", textRun)
	if p.FollowsRunID != run || len(p.Prior) != 1 || p.Prior[0].Answer != "done" {
		t.Fatalf("continuation = %+v", p)
	}
}

// TestLegacyGrantRowsStayReadable checks that runs recorded under grants,
// before ADR 0011, read back with their grants, denied operations and
// child modes, next to a run recorded now.
func TestLegacyGrantRowsStayReadable(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	conv, childConv := strings.Repeat("c", idLen), strings.Repeat("d", idLen)
	parent, child := strings.Repeat("1", idLen), strings.Repeat("2", idLen)
	parentGrant, childGrant := strings.Repeat("3", idLen), strings.Repeat("4", idLen)
	req, delegateOp, deniedOp := strings.Repeat("5", idLen), strings.Repeat("6", idLen), strings.Repeat("7", idLen)
	execAll(t, s.db,
		stmt{"INSERT INTO conversations (id, workspace, endpoint, upstream, model, created_at, updated_at, activity) VALUES (?, '/ws', ?, 'openai', 'm1', 1, 1, 1)", []any{conv, bind("/ws").Endpoint}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome) VALUES (?, ?, 1, 1, 9, 'completed')", []any{parent, conv}},
		stmt{"INSERT INTO messages (conversation_id, seq, run_id, role, content, created_at) VALUES (?, 1, ?, 'user', 'legacy task', 1)", []any{conv, parent}},
		stmt{"INSERT INTO work_runs (run_id, agent_id, instance_id, computer, initiator, instruction_seq, provider, state, next_seq) VALUES (?, 'agent', 'inst', 'local', 'user', 1, 'soma', 'completed', 5)", []any{parent}},
		stmt{"INSERT INTO grants VALUES (?, ?, 1, 'read_only', 'workspace', '/ws', 1, 'alice', 'cli_flag', 'run', 1)", []any{parentGrant, parent}},
		stmt{"INSERT INTO model_requests (id, run_id, seq, number, started_at, finished_at, outcome, upstream) VALUES (?, ?, 2, 1, 2, 3, 'completed', 'reported')", []any{req, parent}},
		stmt{`INSERT INTO operations (id, run_id, seq, request_id, call_id, tool, decision, grant_id, started_at, settled_at, outcome, effect, position)
VALUES (?, ?, 3, ?, 'call_d', 'delegate', 'allowed', ?, 3, 8, 'ok', 'none', 0)`, []any{delegateOp, parent, req, parentGrant}},
		stmt{`INSERT INTO operations (id, run_id, seq, request_id, call_id, tool, decision, grant_id, started_at, settled_at, outcome, effect, position)
VALUES (?, ?, 4, ?, 'call_w', 'write', 'denied', ?, 3, 3, 'denied', 'none', 1)`, []any{deniedOp, parent, req, parentGrant}},
		stmt{"INSERT INTO conversations (id, workspace, endpoint, upstream, model, created_at, updated_at, activity) VALUES (?, '/ws', ?, 'openai', 'm1', 4, 4, 2)", []any{childConv, bind("/ws").Endpoint}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome) VALUES (?, ?, 1, 4, 7, 'completed')", []any{child, childConv}},
		stmt{"INSERT INTO messages (conversation_id, seq, run_id, role, content, created_at) VALUES (?, 1, ?, 'user', 'legacy brief', 4)", []any{childConv, child}},
		stmt{"INSERT INTO work_runs (run_id, agent_id, instance_id, computer, initiator, instruction_seq, provider, state, next_seq) VALUES (?, 'agent2', 'inst', 'local', 'user', 1, 'soma', 'completed', 2)", []any{child}},
		stmt{"INSERT INTO grants VALUES (?, ?, 1, 'read_only', 'workspace', '/ws', 1, ?, 'cli_flag', 'run', 4)", []any{childGrant, child, "run:" + parent}},
		stmt{`INSERT INTO delegations (child_run_id, parent_run_id, root_run_id, depth, allow_delegation, request_id, call_id, operation_id,
parent_grant_id, brief_sha256, objective_rev, accepted_at) VALUES (?, ?, ?, 1, 0, ?, 'call_d', ?, ?, ?, 0, 4)`,
			[]any{child, parent, parent, req, delegateOp, parentGrant, strings.Repeat("e", 64)}},
	)
	closeStore(t, s)
	s = open(t, dir)

	rec := inspect(t, s, parent)
	if g := rec.LegacyGrant; g == nil || g.ID != parentGrant || g.Mode != "read_only" || g.Scope != "workspace" || g.Root != "/ws" ||
		!g.Bounded || g.Granter != "alice" || g.Via != "cli_flag" || g.Duration != "run" || g.DerivedFrom != "" || g.At.IsZero() {
		t.Fatalf("legacy grant = %+v", g)
	}
	if !rec.Tools || kinds(rec.Entries) != "ROO" {
		t.Fatalf("legacy run: tools %v, entries %s", rec.Tools, kinds(rec.Entries))
	}
	if o := rec.Entries[2].Operation; o.ID != deniedOp || o.Decision != "denied" || o.Outcome != "denied" || o.Effect != "none" || o.LegacyGrantID != parentGrant {
		t.Fatalf("legacy denied operation = %+v", o)
	}
	if got := states(rec.Calls); got != "0:call_d=confirmed 1:call_w=refused" {
		t.Fatalf("legacy calls = %s", got)
	}
	if len(rec.Children) != 1 || rec.Children[0].RunID != child || rec.Children[0].LegacyMode != "read_only" || rec.Children[0].Outcome != "completed" {
		t.Fatalf("legacy children = %+v", rec.Children)
	}
	cr := inspect(t, s, child)
	if g := cr.LegacyGrant; g == nil || g.Mode != "read_only" || g.Granter != "run:"+parent || g.Via != "delegation" || g.DerivedFrom != parentGrant {
		t.Fatalf("legacy child grant = %+v", g)
	}
	if !cr.Tools || cr.Initiator != "delegation" || cr.DelegatedBy != parent || cr.Depth != 1 {
		t.Fatalf("legacy child = %+v", cr)
	}

	// A run recorded now next to them has no legacy grant.
	for _, tools := range []bool{agentRun, textRun} {
		p := begin(t, s, "", "new task", tools)
		if r := inspect(t, s, p.RunID); r.LegacyGrant != nil || r.Tools != tools {
			t.Errorf("new run (tools %v): tools %v, legacy grant %+v", tools, r.Tools, r.LegacyGrant)
		}
	}
}
