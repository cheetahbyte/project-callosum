package history

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func steer(t *testing.T, s *Store, p *Pending, message string) SteerReceipt {
	t.Helper()
	rec, err := s.Steer(context.Background(), "/ws", p.RunID, message, randomID())
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	return rec
}

func steeringStates(rec RunRecord) string {
	var parts []string
	for _, st := range rec.Steering {
		req := "none"
		if st.RequestID != "" {
			req = st.RequestID[:6]
		}
		parts = append(parts, fmt.Sprintf("%d:%s@%s", st.Seq, st.State, req))
	}
	return strings.Join(parts, " ")
}

func ids(steering []Steering) string {
	var out []string
	for _, st := range steering {
		out = append(out, st.ID)
	}
	return strings.Join(out, ",")
}

func steeringRows(t *testing.T, dir string) int {
	t.Helper()
	var n int
	must(t, rawDB(t, dir).QueryRowContext(t.Context(), "SELECT count(*) FROM steering").Scan(&n))
	return n
}

func TestSteeringSerializesWithRequestsOperationsAndCompletion(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	p := begin(t, s, "", "objective", agentRun)

	first := steer(t, s, p, "first")
	if first.State != SteeringPending || first.InFlight != "none" || first.Seq != 1 || first.ConversationID != p.ID {
		t.Fatalf("first = %+v", first)
	}
	req1 := randomID()
	must(t, p.BeginRequest(ctx, req1, 1, first.ID))
	if err := p.BeginRequest(ctx, randomID(), 2, first.ID); !errors.Is(err, ErrInvalid) || s.Failed() {
		t.Fatalf("second delivery: %v (failed %t)", err, s.Failed())
	}
	if rec := inspect(t, s, p.RunID); kinds(rec.Entries) != "R" || steeringStates(rec) != "1:delivered@"+req1[:6] {
		t.Fatalf("after delivery: %s %s", kinds(rec.Entries), steeringStates(rec))
	}

	second := steer(t, s, p, "second")
	if second.InFlight != "request" || second.Seq != 2 {
		t.Fatalf("second = %+v", second)
	}
	must(t, p.FinishRequest(ctx, req1, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &ReplyRecord{
		Calls: []ReplyCall{call(0, "call_w", "write", `{}`)},
	}}))
	err := p.BeginOperation(ctx, Intent{ID: randomID(), RequestID: req1, CallID: "call_w", Tool: "write", Decision: "allowed"})
	if !errors.Is(err, ErrSteered) || s.Failed() {
		t.Fatalf("intent while steered: %v (failed %t)", err, s.Failed())
	}
	rec := inspect(t, s, p.RunID)
	if kinds(rec.Entries) != "R" || states(rec.Calls) != "0:call_w=not_started" {
		t.Fatalf("after refused intent: %s %s", kinds(rec.Entries), states(rec.Calls))
	}

	pending, err := p.CloseAcceptance(ctx)
	must(t, err)
	if ids(pending) != second.ID {
		t.Fatalf("pending at completion = %q", ids(pending))
	}
	third := steer(t, s, p, "third")
	pending, err = p.PendingSteering(ctx)
	must(t, err)
	if ids(pending) != second.ID+","+third.ID || pending[1].Content != "third" {
		t.Fatalf("pending = %+v", pending)
	}
	req2 := randomID()
	must(t, p.BeginRequest(ctx, req2, 2, second.ID, third.ID))
	must(t, p.FinishRequest(ctx, req2, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &ReplyRecord{
		Calls: []ReplyCall{call(0, "call_r", "read", `{}`)},
	}}))

	op := intent(t, p, req2, "call_r", "read", "allowed", 0)
	fourth := steer(t, s, p, "fourth")
	if fourth.InFlight != "operation" || fourth.OperationID != op || fourth.Tool != "read" {
		t.Fatalf("fourth = %+v", fourth)
	}
	settle(t, p, op, ok("contents"))
	req3 := randomID()
	must(t, p.BeginRequest(ctx, req3, 3, fourth.ID))
	must(t, p.FinishRequest(ctx, req3, RequestResult{Outcome: "completed", Upstream: "reported", Reply: &ReplyRecord{Text: "done"}}))

	pending, err = p.CloseAcceptance(ctx)
	must(t, err)
	if len(pending) != 0 {
		t.Fatalf("pending after delivery = %+v", pending)
	}
	before := steeringRows(t, dir)
	if _, err := s.Steer(ctx, "/ws", p.RunID, "too late", randomID()); !errors.Is(err, ErrFinishing) {
		t.Fatalf("steer while finishing: %v", err)
	}
	must(t, p.Finish(ctx, "done", "completed"))
	if _, err := s.Steer(ctx, "/ws", p.RunID, "after", randomID()); !errors.Is(err, ErrNotActive) {
		t.Fatalf("steer after finish: %v", err)
	}
	if n := steeringRows(t, dir); n != before {
		t.Fatalf("refusals recorded %d rows", n-before)
	}
	want := fmt.Sprintf("1:delivered@%s 2:delivered@%s 3:delivered@%s 4:delivered@%s", req1[:6], req2[:6], req2[:6], req3[:6])
	if got := steeringStates(inspect(t, s, p.RunID)); got != want {
		t.Fatalf("final states %s, want %s", got, want)
	}
}

func TestSteerRefusesWithoutRecording(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	live := begin(t, s, "", "live", textRun)
	dead := begin(t, s, "", "dead", textRun)
	abandon(t, dead)
	done := turn(t, s, bind("/ws"), "", "done", "answer", "completed")
	other := begin(t, s, "", "elsewhere", textRun)

	original, err := s.Steer(ctx, "/ws", live.RunID, "change it", "steer-1")
	must(t, err)
	for _, tc := range []struct {
		name, ws, run, msg, req string
		want                    error
	}{
		{"unknown run", "/ws", "abcdef12", "x", randomID(), ErrRunNotFound},
		{"other workspace", "/other", other.RunID, "x", randomID(), ErrRunWorkspace},
		{"dead run", "/ws", dead.RunID, "x", randomID(), ErrNotActive},
		{"finished run", "/ws", done.RunID, "x", randomID(), ErrNotActive},
		{"empty message", "/ws", live.RunID, " ", randomID(), ErrInvalid},
		{"long message", "/ws", live.RunID, strings.Repeat("x", MaxSteeringBytes+1), randomID(), ErrInvalid},
		{"same ID, other message", "/ws", live.RunID, "other", "steer-1", ErrInvalid},
		{"same ID, other run", "/ws", other.RunID, "change it", "steer-1", ErrInvalid},
		{"ID of a run", "/ws", live.RunID, "x", inspect(t, s, other.RunID).ClientRequest, ErrInvalid},
	} {
		if _, refused := s.Steer(ctx, tc.ws, tc.run, tc.msg, tc.req); !errors.Is(refused, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, refused, tc.want)
		}
	}
	if n := steeringRows(t, dir); n != 1 {
		t.Fatalf("steering rows = %d, want 1", n)
	}
	if _, err = s.Begin(ctx, bind("/ws"), "", "prompt", Options{ClientRequest: "steer-1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Begin with a steering request ID: %v", err)
	}

	req := randomID()
	must(t, live.BeginRequest(ctx, req, 1, original.ID))
	must(t, live.Finish(ctx, "", "failed"))
	resent, err := s.Steer(ctx, "/ws", live.RunID[:8], "change it", "steer-1")
	must(t, err)
	if !resent.Duplicate || resent.ID != original.ID || resent.State != SteeringDelivered || resent.RequestID != req {
		t.Fatalf("resent = %+v", resent)
	}
}

func TestUndeliveredSteeringIsShownButNeverSent(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	cancelled := begin(t, s, "", "objective", textRun)
	steer(t, s, cancelled, "too late")
	must(t, cancelled.Finish(ctx, "", "cancelled"))
	closePending(t, cancelled)
	if got := steeringStates(inspect(t, s, cancelled.RunID)); got != "1:undelivered@none" {
		t.Fatalf("cancelled: %s", got)
	}

	died := begin(t, s, cancelled.ID, "again", textRun)
	steer(t, s, died, "lost")
	abandon(t, died)
	recoverAll(t, s)
	turns := show(t, s, "/ws", cancelled.ID)
	if len(turns) != 2 || len(turns[0].Steering) != 1 || len(turns[1].Steering) != 1 {
		t.Fatalf("turns = %+v", turns)
	}
	for i, want := range []string{"too late", "lost"} {
		if st := turns[i].Steering[0]; st.State != SteeringUndelivered || st.Content != want || st.RequestID != "" {
			t.Errorf("turn %d steering = %+v", i, st)
		}
	}
}

func TestFollowUpSnapshotHoldsMetadataOnly(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	ctx := context.Background()
	const marker = "SECRET-MARKER-31"
	earlier := turn(t, s, bind("/ws"), "", "earlier prompt", "earlier answer", "completed")
	live := retain(t, s, earlier.ID, "OBJECTIVE", agentRun)
	r1 := reply(t, live, 1, ReplyRecord{Text: "reading " + marker, Calls: []ReplyCall{
		call(0, "call_1", "read", `{"path":"`+marker+`.txt"}`), call(1, "call_2", "list", `{"path":"."}`),
	}})
	settle(t, live, intent(t, live, r1, "call_1", "read", "allowed", 0), ok("file says "+marker))
	intent(t, live, r1, "call_2", "list", "allowed", 1)
	steering := steer(t, s, live, "focus on tests")

	f, err := s.Begin(ctx, bind("/ws"), "", "how is it going?", Options{
		ClientRequest: "follow-1", SideOf: live.RunID[:8], SideKind: SideFollowUp,
		Check: func(prior []Turn, snapshot string) error {
			if len(prior) != 0 || !strings.Contains(snapshot, "OBJECTIVE") {
				t.Errorf("Check(%d turns, %q)", len(prior), snapshot)
			}
			return nil
		},
	})
	must(t, err)
	snap := f.Snapshot
	for _, want := range []string{
		snapshotHeader, "Earlier turn 1 [completed]\nuser: earlier prompt\nassistant: earlier answer",
		"Live run " + live.RunID + " [working]\nobjective: OBJECTIVE\nsteer " + steering.ID + " seq=1 [pending]: focus on tests\nrequests sent: 1",
		"- operation tool=read decision=allowed outcome=ok effect=none\n- operation tool=list decision=allowed in progress",
	} {
		if !strings.Contains(snap, want) {
			t.Errorf("snapshot lacks %q:\n%s", want, snap)
		}
	}
	if strings.Contains(snap, marker) || strings.Contains(snap, `"path"`) {
		t.Errorf("snapshot holds payloads:\n%s", snap)
	}
	must(t, f.Finish(ctx, "fine", "completed"))
	closePending(t, f)
	rec := inspect(t, s, f.RunID)
	if rec.SideOf != live.RunID || rec.SideKind != SideFollowUp || rec.SnapshotBytes != len(snap) || rec.Tools || rec.ConversationID == earlier.ID {
		t.Fatalf("follow-up record = %+v", rec)
	}
	if shown := show(t, s, "/ws", f.ID); len(shown) != 1 || shown[0].Snapshot != snap {
		t.Fatalf("follow-up turn = %+v", shown)
	}
	if r := inspect(t, s, live.RunID); r.SnapshotBytes != 0 || r.SideKind != "" {
		t.Fatalf("primary record = %+v", r)
	}

	resend := Options{ClientRequest: "follow-1", SideOf: live.RunID, SideKind: SideFollowUp}
	var dup *DuplicateError
	if _, err := s.Begin(ctx, bind("/ws"), "", "how is it going?", resend); !errors.As(err, &dup) || dup.RunID != f.RunID {
		t.Fatalf("resend while live: %v", err)
	}
	must(t, live.Finish(ctx, "", "cancelled"))
	closePending(t, live)
	if _, err := s.Begin(ctx, bind("/ws"), earlier.ID, "how is it going?", opts(textRun)); err != nil && !errors.Is(err, ErrInvalid) {
		t.Fatalf("unrelated continuation: %v", err)
	}
	cont := Options{ClientRequest: "follow-1"}
	if _, err := s.Begin(ctx, bind("/ws"), earlier.ID[:6], "how is it going?", cont); !errors.As(err, &dup) || dup.RunID != f.RunID {
		t.Fatalf("resend after finish: %v", err)
	}
	if _, err := s.Begin(ctx, bind("/ws"), earlier.ID, "something else", cont); !errors.Is(err, ErrInvalid) {
		t.Fatalf("other input: %v", err)
	}
}

func TestSnapshotDropsOldTurnsThenCuts(t *testing.T) {
	big := strings.Repeat("é", MaxSnapshotBytes/3)
	earlier := []string{"OLDEST " + big, "OLDER " + big, "RECENT"}
	s := capSnapshot(earlier, "Live run R\nobjective: short")
	if len(s) > MaxSnapshotBytes || strings.Contains(s, "OLDEST") || !strings.Contains(s, snapshotOmitted) ||
		!strings.Contains(s, "OLDER") || !strings.Contains(s, "RECENT") || !strings.HasSuffix(s, "objective: short") {
		t.Fatalf("dropped: %d bytes:\n%.300s", len(s), s)
	}
	s = capSnapshot(earlier, "Live run R\nobjective: "+big+big+big)
	if len(s) > MaxSnapshotBytes || strings.Contains(s, "RECENT") || !strings.HasSuffix(s, snapshotCut) || !strings.Contains(s, "objective: é") ||
		!strings.HasPrefix(s, snapshotHeader+"\n\n"+snapshotOmitted) {
		t.Fatalf("cut: %d bytes, suffix %q", len(s), s[len(s)-80:])
	}
	if !strings.HasSuffix(strings.TrimSuffix(s, snapshotCut), "é") {
		t.Fatalf("cut inside a rune")
	}
}

func TestVersionFourStoreMigratesAndKeepsSideRuns(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	old, err := openWith(ctx, dir, migrations[:4])
	must(t, err)
	conv, side := strings.Repeat("c", idLen), strings.Repeat("d", idLen)
	primary, asked := strings.Repeat("1", idLen), strings.Repeat("2", idLen)
	endpoint := bind("/ws").Endpoint
	execAll(t, old.db,
		stmt{"INSERT INTO conversations VALUES (?, '/ws', ?, 'openai', 'm1', 1, 1, 1)", []any{conv, endpoint}},
		stmt{"INSERT INTO conversations VALUES (?, '/ws', ?, 'openai', 'm1', 2, 2, 2)", []any{side, endpoint}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome) VALUES (?, ?, 1, 1, 3, 'completed')", []any{primary, conv}},
		stmt{"INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome) VALUES (?, ?, 1, 2, 2, 'completed')", []any{asked, side}},
		stmt{"INSERT INTO messages VALUES (?, 1, ?, 'user', 'task', 1)", []any{conv, primary}},
		stmt{"INSERT INTO messages VALUES (?, 2, ?, 'assistant', 'done', 3)", []any{conv, primary}},
		stmt{"INSERT INTO messages VALUES (?, 1, ?, 'user', 'question', 2)", []any{side, asked}},
		stmt{"INSERT INTO messages VALUES (?, 2, ?, 'assistant', 'answer', 2)", []any{side, asked}},
		stmt{`INSERT INTO work_runs (run_id, agent_id, instance_id, computer, initiator, instruction_seq, provider, state, next_seq, client_request_id)
VALUES (?, 'agent', 'inst', 'local', 'user', 1, 'soma', 'completed', 2, 'req-primary')`, []any{primary}},
		stmt{`INSERT INTO work_runs (run_id, agent_id, instance_id, computer, initiator, instruction_seq, provider, state, next_seq, client_request_id, side_of_run_id)
VALUES (?, 'agent', 'inst', 'local', 'user', 1, 'soma', 'completed', 2, 'req-side', ?)`, []any{asked, primary}},
		stmt{"INSERT INTO grants VALUES (?, ?, 1, 'read_only', 'workspace', '/ws', 1, 'bob', 'cli_flag', 'run', 1)", []any{strings.Repeat("3", idLen), primary}},
		stmt{"INSERT INTO grants VALUES (?, ?, 1, 'none', 'workspace', '/ws', 1, 'bob', 'cli_flag', 'run', 2)", []any{strings.Repeat("4", idLen), asked}},
	)
	closeStore(t, old)
	tables := []string{"conversations", "runs", "messages", "grants"}
	dump := columnDump(t, dir, tables...)
	before := dump()

	s := open(t, dir)
	if v := rawVersion(t, dir); v != len(migrations) || v != latestVersion {
		t.Fatalf("version = %d", v)
	}
	if after := dump(); after != before {
		t.Fatalf("migration changed data:\nbefore %s\nafter  %s", before, after)
	}
	rec := inspect(t, s, asked)
	if rec.SideOf != primary || rec.SideKind != SideQuestion || rec.SnapshotBytes != 0 || len(rec.Steering) != 0 || rec.AgentID != "agent" {
		t.Fatalf("migrated side run = %+v", rec)
	}
	if rec := inspect(t, s, primary); rec.SideKind != "" || rec.SideOf != "" || rec.Outcome != "completed" {
		t.Fatalf("migrated primary = %+v", rec)
	}
	var dup *DuplicateError
	_, err = s.Begin(ctx, bind("/ws"), "", "question", Options{ClientRequest: "req-side", SideOf: primary})
	if !errors.As(err, &dup) || dup.RunID != asked {
		t.Fatalf("resent migrated question: %v", err)
	}
	if shown := show(t, s, "/ws", conv); len(shown) != 1 || shown[0].Answer != "done" || len(shown[0].Steering) != 0 {
		t.Fatalf("migrated turns = %+v", shown)
	}
}

func TestNotificationNeitherRefusesCallsNorSupersedesChildren(t *testing.T) {
	s := open(t, t.TempDir())
	ctx := context.Background()
	p := root(t, s, allowAll())
	child := admit(t, p, 1, false)
	id := randomID()
	note, err := s.Notify(ctx, "/ws", p.RunID, "NOTE-TEXT", id)
	must(t, err)
	again, err := s.Notify(ctx, "/ws", p.RunID, "NOTE-TEXT", id)
	must(t, err)
	if !again.Duplicate || again.ID != note.ID {
		t.Fatalf("repeated notification = %+v", again)
	}

	req := reply(t, p, 2, ReplyRecord{Calls: []ReplyCall{call(0, "call_a", "read", `{}`), call(1, "call_b", "read", `{}`)}})
	settle(t, p, intent(t, p, req, "call_a", "read", "allowed", 0), ok("a"))
	must(t, child.Pending.FinishNotice(ctx, "ok", "completed", ""))
	must(t, p.BeginRequestWith(ctx, randomID(), 3, []string{note.ID}, []string{child.RunID}))
	if l := link(t, s, p.RunID, child.RunID); l.Superseded {
		t.Fatalf("a notification superseded the child: %+v", l)
	}
	turns := show(t, s, "/ws", p.ID)
	if got := turns[0]; len(got.Steering) != 1 || !got.Steering[0].Notification || got.Steering[0].State != SteeringDelivered || got.Notices[0].Superseded {
		t.Fatalf("saved turn = %+v", got)
	}
	if record, _ := buildHandoff(p.ID, turns); strings.Contains(record, "NOTE-TEXT") {
		t.Fatalf("a notification became a standing instruction: %s", record)
	}

	steer(t, s, p, "user correction")
	err = p.BeginOperation(ctx, Intent{ID: randomID(), RequestID: req, CallID: "call_b", Position: 1, Tool: "read", Decision: "allowed"})
	if !errors.Is(err, ErrSteered) {
		t.Fatalf("call after user steering: %v", err)
	}
}
