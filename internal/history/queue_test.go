package history

import (
	"errors"
	"strings"
	"testing"
)

func enqueueAfter(t *testing.T, s *Store, p *Pending, workspace string, messages ...string) []QueuedMessage {
	t.Helper()
	out := make([]QueuedMessage, len(messages))
	for i, message := range messages {
		m, err := s.Enqueue(t.Context(), workspace, p.ID, p.RunID, message, "req-"+message)
		must(t, err)
		out[i] = m
	}
	return out
}

func readQueue(t *testing.T, s *Store, workspace, conversation string) Queue {
	t.Helper()
	q, err := s.ReadQueue(t.Context(), workspace, conversation)
	must(t, err)
	return q
}

func wantQueue(t *testing.T, s *Store, workspace, conversation, want string) Queue {
	t.Helper()
	q := readQueue(t, s, workspace, conversation)
	parts := make([]string, len(q.Messages))
	for i, m := range q.Messages {
		parts[i] = m.Content + "=" + m.State
		if m.HoldReason != "" {
			parts[i] += ":" + m.HoldReason
		}
	}
	if got := strings.Join(parts, " "); got != want {
		t.Fatalf("queue = %q, want %q", got, want)
	}
	return q
}

func beginQueued(t *testing.T, s *Store, m QueuedMessage, prompt string) (*Pending, error) {
	t.Helper()
	o := opts(textRun)
	o.QueuedMessageID = m.ID
	return s.Begin(t.Context(), bind("/ws"), m.ConversationID, prompt, o)
}

func runQueued(t *testing.T, s *Store, m QueuedMessage, outcome string) *Pending {
	t.Helper()
	p, err := beginQueued(t, s, m, m.Content)
	must(t, err)
	defer closePending(t, p)
	must(t, p.Finish(t.Context(), "", outcome))
	return p
}

func TestQueueBlocksRetirementUntilDiscarded(t *testing.T) {
	for name, tc := range map[string]struct{ outcome, state string }{
		"queued": {"completed", "next=queued"},
		"held":   {"cancelled", "next=held:cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			s := open(t, t.TempDir())
			a := turn(t, s, bind(cleanupPath), "", "work", "", tc.outcome)
			m := enqueueAfter(t, s, a, cleanupPath, "next")[0]
			c, p := eligibleCheckout(t, s)
			wantQueue(t, s, cleanupPath, a.ID, tc.state)
			reason, err := s.PendingWork(t.Context(), cleanupPath)
			must(t, err)
			if reason != "a queued message has not started" {
				t.Fatalf("pending work = %q", reason)
			}
			reason, err = s.PendingWork(t.Context(), "/data/workspaces/two")
			if err != nil || reason != "" {
				t.Fatalf("pending work elsewhere = %q, %v", reason, err)
			}
			_, err = s.BeginRetirement(t.Context(), retirementOf(c), p.Revision, cleanupKey)
			wantErr(t, err, ErrCleanupChanged)
			_, err = s.DiscardQueued(t.Context(), cleanupPath, a.ID, m.ID)
			must(t, err)
			reason, err = s.PendingWork(t.Context(), cleanupPath)
			if err != nil || reason != "" {
				t.Fatalf("pending work after the discard = %q, %v", reason, err)
			}
			retire(t, s, c, p)
		})
	}
}

func TestQueueRefusesARetiredWorkspace(t *testing.T) {
	s := open(t, t.TempDir())
	a := turn(t, s, bind(cleanupPath), "", "work", "", "completed")
	c, p := eligibleCheckout(t, s)
	r := retire(t, s, c, p)
	_, err := s.Enqueue(t.Context(), cleanupPath, a.ID, a.RunID, "next", "req-next")
	wantErr(t, err, ErrWorkspaceRetired)
	wantQueue(t, s, cleanupPath, a.ID, "")
	_, err = s.RecordRetirementStep(t.Context(), r.ID, RetirementStep{Name: "restore", Outcome: "done"}, RetirementRestored)
	must(t, err)
	enqueueAfter(t, s, a, cleanupPath, "next")
	wantQueue(t, s, cleanupPath, a.ID, "next=queued")
}

func TestQueueRefusesTurnsOutOfOrder(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	a := turn(t, s, bind("/ws"), "", "work", "", "completed")
	queued := enqueueAfter(t, s, a, "/ws", "first", "second")

	_, err := s.Begin(t.Context(), bind("/ws"), a.ID, "manual", opts(textRun))
	wantErr(t, err, ErrQueuePending)
	_, err = beginQueued(t, s, queued[1], "second")
	wantErr(t, err, ErrQueueChanged)
	edited, err := s.EditQueued(t.Context(), "/ws", a.ID, queued[0].ID, "edited")
	must(t, err)
	_, err = beginQueued(t, s, queued[0], "first")
	wantErr(t, err, ErrQueueChanged)
	wantQueue(t, s, "/ws", a.ID, "edited=queued second=queued")
	if n := count(t, dir, "runs"); n != 1 {
		t.Fatalf("runs = %d after refusals, want 1", n)
	}

	b := runQueued(t, s, edited, "cancelled")
	_, err = beginQueued(t, s, queued[1], "second")
	wantErr(t, err, ErrQueueChanged)
	q := wantQueue(t, s, "/ws", a.ID, "edited=started second=held:cancelled")
	if q.Messages[0].RunID != b.RunID || q.Messages[1].RunID != "" || q.Ready != "" || q.Releasable != queued[1].ID {
		t.Fatalf("queue = %+v", q)
	}
	if n := count(t, dir, "runs"); n != 2 || s.Failed() {
		t.Fatalf("runs = %d, want 2; store failed = %t", n, s.Failed())
	}
	turn(t, s, bind("/ws"), "", "another conversation", "", "completed")
}

func TestQueueKeepsAMessageWhoseAcceptanceDidNotCommit(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	a := turn(t, s, bind("/ws"), "", "work", "", "completed")
	m := enqueueAfter(t, s, a, "/ws", "next")[0]
	failCommit(s, "accept turn")
	_, err := beginQueued(t, s, m, "next")
	wantErr(t, err, ErrStorage)
	closeStore(t, s)

	s = open(t, dir)
	q := wantQueue(t, s, "/ws", a.ID, "next=queued")
	if q.Ready != m.ID || q.Messages[0].RunID != "" {
		t.Fatalf("queue = %+v", q)
	}
	if turns := show(t, s, "/ws", a.ID); len(turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(turns))
	}
	runQueued(t, s, m, "completed")
	wantQueue(t, s, "/ws", a.ID, "next=started")
}

func TestQueueReleaseAppliesToOneRun(t *testing.T) {
	for _, outcome := range []string{"cancelled", "failed", "incomplete"} {
		t.Run(outcome, func(t *testing.T) {
			s := open(t, t.TempDir())
			a := turn(t, s, bind("/ws"), "", "work", "", "failed")
			queued := enqueueAfter(t, s, a, "/ws", "first", "second")
			_, err := s.ReleaseQueued(t.Context(), "/ws", a.ID, queued[0].ID)
			must(t, err)
			if q := wantQueue(t, s, "/ws", a.ID, "first=queued second=held:failed"); q.Ready != queued[0].ID {
				t.Fatalf("queue = %+v", q)
			}
			runQueued(t, s, queued[0], outcome)
			if q := wantQueue(t, s, "/ws", a.ID, "first=started second=held:"+outcome); q.Ready != "" || q.Releasable != queued[1].ID {
				t.Fatalf("queue = %+v", q)
			}
			_, err = beginQueued(t, s, queued[1], "second")
			wantErr(t, err, ErrQueueChanged)
		})
	}
}

func TestQueueDiscardKeepsTheHoldOfARefusedStart(t *testing.T) {
	s := open(t, t.TempDir())
	a := turn(t, s, bind("/ws"), "", "work", "", "completed")
	queued := enqueueAfter(t, s, a, "/ws", "first", "second")
	must(t, s.HoldQueued(t.Context(), queued[0].ID, "start_refused"))
	wantQueue(t, s, "/ws", a.ID, "first=held:start_refused second=held:start_refused")
	_, err := s.DiscardQueued(t.Context(), "/ws", a.ID, queued[0].ID)
	must(t, err)
	if q := wantQueue(t, s, "/ws", a.ID, "first=discarded second=held:start_refused"); q.Ready != "" || q.Releasable != queued[1].ID {
		t.Fatalf("queue = %+v", q)
	}
	_, err = beginQueued(t, s, queued[1], "second")
	wantErr(t, err, ErrQueueChanged)
}

func TestQueueDiscardOfAReleasedMessageKeepsTheNextHeld(t *testing.T) {
	s := open(t, t.TempDir())
	a := turn(t, s, bind("/ws"), "", "work", "", "completed")
	queued := enqueueAfter(t, s, a, "/ws", "first", "second")
	must(t, s.HoldQueued(t.Context(), queued[0].ID, "start_refused"))
	_, err := s.ReleaseQueued(t.Context(), "/ws", a.ID, queued[0].ID)
	must(t, err)
	_, err = s.DiscardQueued(t.Context(), "/ws", a.ID, queued[0].ID)
	must(t, err)
	wantQueue(t, s, "/ws", a.ID, "first=discarded second=held:start_refused")
}

func TestQueueHoldsAMessageWhoseAwaitedRunDidNotComplete(t *testing.T) {
	s := open(t, t.TempDir())
	a := turn(t, s, bind("/other"), "", "work", "", "cancelled")
	turn(t, s, bind("/other"), a.ID, "manual", "", "completed")
	enqueueAfter(t, s, a, "/other", "next")
	wantQueue(t, s, "/other", a.ID, "next=held:cancelled")
}

func TestQueueSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	a := turn(t, s, bind("/ws"), "", "work", "", "completed")
	queued := enqueueAfter(t, s, a, "/ws", "first", "second", "third", "fourth")
	b := runQueued(t, s, queued[0], "failed")
	_, err := s.DiscardQueued(t.Context(), "/ws", a.ID, queued[1].ID)
	must(t, err)
	const held = "first=started second=discarded third=held:failed fourth=held:failed"
	wantQueue(t, s, "/ws", a.ID, held)
	closeStore(t, s)

	s = open(t, dir)
	q := wantQueue(t, s, "/ws", a.ID, held)
	if q.Messages[0].RunID != b.RunID || q.Releasable != queued[2].ID {
		t.Fatalf("queue = %+v", q)
	}
	for i, m := range q.Messages {
		if m.ID != queued[i].ID || m.RequestID != queued[i].RequestID || !m.CreatedAt.Equal(queued[i].CreatedAt) {
			t.Errorf("message %d = %+v, want %+v", i, m, queued[i])
		}
	}
	_, err = s.ReleaseQueued(t.Context(), "/ws", a.ID, queued[2].ID)
	must(t, err)
	closeStore(t, s)

	s = open(t, dir)
	if q = wantQueue(t, s, "/ws", a.ID, "first=started second=discarded third=queued fourth=held:failed"); q.Ready != queued[2].ID {
		t.Fatalf("queue = %+v", q)
	}
}

func TestQueuedNotificationKeepsItsOriginAcrossReopen(t *testing.T) {
	const text = "[Runtime notification] job ended"
	ctx, dir := t.Context(), t.TempDir()
	s := open(t, dir)
	a := turn(t, s, bind("/ws"), "", "work", "", "completed")
	note, err := s.EnqueueNotification(ctx, "/ws", a.ID, a.RunID, text, "note", "")
	must(t, err)
	quoted, err := s.Enqueue(ctx, "/ws", a.ID, a.RunID, text, "quote")
	must(t, err)
	rewritten, err := s.EnqueueNotification(ctx, "/ws", a.ID, a.RunID, text, "rewritten", "")
	must(t, err)
	rewritten, err = s.EditQueued(ctx, "/ws", a.ID, rewritten.ID, "my own words")
	must(t, err)
	closeStore(t, s)

	s = open(t, dir)
	for i, m := range readQueue(t, s, "/ws", a.ID).Messages {
		if m.Notification != (i == 0) {
			t.Errorf("queued message %d = %+v", i, m)
		}
	}
	for _, m := range []QueuedMessage{note, quoted, rewritten} {
		runQueued(t, s, m, "completed")
	}
	closeStore(t, s)

	s = open(t, dir)
	turns := show(t, s, "/ws", a.ID)
	_, transcript, err := s.Transcript(ctx, "/ws", a.ID)
	must(t, err)
	if len(turns) != 4 || len(transcript) != 4 {
		t.Fatalf("turns = %d, transcript = %d, want 4", len(turns), len(transcript))
	}
	for i := range turns {
		if want := i == 1; turns[i].Notification != want || transcript[i].Notification != want {
			t.Errorf("turn %d is a notification: %t, in the transcript %t; want %t", i, turns[i].Notification, transcript[i].Notification, want)
		}
	}
	record, _ := buildHandoff(a.ID, turns)
	if strings.Count(record, "\nnotification: "+text) != 1 || strings.Count(record, "\nuser: "+text) != 1 {
		t.Errorf("handoff = %s", record)
	}
}

func TestVersionThirtyFourStoreAddsMessageQueue(t *testing.T) {
	dir := t.TempDir()
	s, err := openWith(t.Context(), dir, migrations[:34])
	must(t, err)
	old := turn(t, s, bind("/ws"), "", "before", "answer", "completed")
	closeStore(t, s)
	dump := columnDump(t, dir, tableNames(t, rawDB(t, dir))...)
	before := dump()

	s = open(t, dir)
	if v := rawVersion(t, dir); v != latestVersion {
		t.Fatalf("version = %d, want %d", v, latestVersion)
	}
	if got, want := schemaText(t, dir), freshSchema(t); got != want {
		t.Fatalf("upgraded schema differs from a fresh store:\ngot  %s\nwant %s", got, want)
	}
	if after := dump(); after != before {
		t.Fatalf("upgrade changed saved history:\nbefore %s\nafter  %s", before, after)
	}
	if got := brief(show(t, s, "/ws", old.ID)); got != `{"before" "answer" completed}` {
		t.Fatalf("upgraded turns = %s", got)
	}
	m := enqueueAfter(t, s, old, "/ws", "next")[0]
	runQueued(t, s, m, "completed")
	wantQueue(t, s, "/ws", old.ID, "next=started")
}

func TestQueueProbesDoNotTakeEachOtherForAnOwner(t *testing.T) {
	s := open(t, t.TempDir())
	probe, err := lockProbe(s.root, "turns/probe.lock")
	must(t, err)
	defer func() { _ = probe.Close() }()
	if live, liveErr := s.live("probe"); liveErr != nil || live {
		t.Errorf("live beside a probe = %v, %v", live, liveErr)
	}
	must(t, probe.Close())
	owner, err := lockTry(s.root, "turns/probe.lock")
	must(t, err)
	defer func() { _ = owner.Close() }()
	if live, err := s.live("probe"); err != nil || !live {
		t.Errorf("live beside an owner = %v, %v", live, err)
	}
}

func TestQueueAndAutomationsDoNotShareRequestIDs(t *testing.T) {
	ctx := t.Context()
	s := open(t, t.TempDir())
	p, err := s.Begin(ctx, bind("/ws"), "", "hello", opts(agentRun))
	must(t, err)
	defer closePending(t, p)
	_, err = s.Enqueue(ctx, "/ws", p.ID, p.RunID, "queued", "queue-1")
	must(t, err)
	if _, _, err = s.AcceptAutomation(ctx, scheduled("queue-1")); !errors.Is(err, ErrRequestReused) {
		t.Errorf("automation with a queued request = %v", err)
	}
	a, _, err := s.AcceptAutomation(ctx, scheduled("auto-1"))
	must(t, err)
	defer func() { _ = a.Close() }()
	if _, err = s.Enqueue(ctx, "/ws", p.ID, p.RunID, "other", "auto-1"); !errors.Is(err, ErrRequestReused) {
		t.Errorf("queue with an automation's request = %v", err)
	}
	if q := readQueue(t, s, "/ws", p.ID); len(q.Messages) != 1 || s.Failed() {
		t.Errorf("queue = %+v, store failed = %v", q.Messages, s.Failed())
	}
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}
