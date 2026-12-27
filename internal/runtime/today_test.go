package runtime_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func readToday(t *testing.T, rt *runtime.Runtime) runtime.TodayView {
	t.Helper()
	view, err := rt.ReadToday(t.Context())
	if err != nil || view.Version != runtime.ReadVersion || len(view.Errors) != 0 {
		t.Fatalf("today = %+v, %v", view, err)
	}
	return view
}

func todayDB(t *testing.T, data string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(data, "history.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestReadTodayEmptyNeedsNoWorkspace(t *testing.T) {
	view := readToday(t, runtime.New(runtime.Options{DataDir: filepath.Join(t.TempDir(), "data")}))
	if view.ReadAt.IsZero() || view.Decisions == nil || view.Active == nil || view.Outcomes == nil ||
		len(view.Decisions)+len(view.Active)+len(view.Outcomes) != 0 {
		t.Fatalf("empty today = %+v", view)
	}
}

const todayQuestion = `{"question":"Which release window?","options":[{"id":"mon","label":"Monday"},{"id":"fri","label":"Friday"}]}`

func TestReadTodayCombinesProjectsAndMovesFinishedWork(t *testing.T) {
	s := setupTwoProjects(t)
	gate := lifeNewGate()
	gateway := newScripted(t, func(n int, req wire.Request) string {
		switch {
		case strings.Contains(allText(req), "private-objective"):
			return answer("private-answer")
		case strings.Contains(allText(req), "Plan release"):
			if strings.Contains(allText(req), "Tuesday") {
				return answer("planned")
			}
			return calls(callBlock("q", "ask_user", todayQuestion))
		}
		return lifeStep(gate)(n, req)
	})
	duty := assign(t, s.crumbleRT, s.assistant.ID, "private-objective")
	work := trigger(t, s.crumbleRT, gateway, duty.ID, "nightly")
	cortexDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	direct := runtime.New(runtime.Options{DataDir: s.data, Workspace: cortexDir})
	live := lifeStart(t, direct, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, gate)
	running := live.seen.accepted(t)

	ctx, cancel := context.WithCancel(deadline(t))
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, workErr := s.crumbleRT.AssignWork(ctx, s.crumble.ID, s.assistant.ID, "Plan release", runtime.AgentRunOptions{Model: gateway.model(), Questions: true})
		done <- workErr
	}()
	client := runtime.New(runtime.Options{DataDir: s.data})
	question := waitUserQuestion(ctx, t, client, done)
	requests := len(gateway.requests())

	view := readToday(t, client)
	if len(view.Decisions) != 1 || len(view.Active) != 1 || len(view.Outcomes) != 1 {
		t.Fatalf("today = %+v, want one row in each section", view)
	}
	d := view.Decisions[0]
	if d.ID != question.ID || d.Question != "Which release window?" || len(d.Options) != 2 || !d.Answerable || d.RunID != question.RunID ||
		d.ConversationID != question.ConversationID || d.AssistantID != s.assistant.ID || d.Assistant != "callo" ||
		d.ProjectID != s.crumble.ID || d.Project != "crumble" {
		t.Errorf("decision = %+v", d)
	}
	a := view.Active[0]
	if a.RunID != running.RunID || a.ConversationID != running.ConversationID || a.Workspace != cortexDir || a.AssistantID != "" ||
		a.ProjectID != "" || a.Project != filepath.Base(cortexDir) || a.Title != "Untitled conversation" || a.StartedAt.IsZero() || a.LastActivityAt.Before(a.StartedAt) {
		t.Errorf("active = %+v", a)
	}
	o := view.Outcomes[0]
	if o.RunID != work.RunID || o.ConversationID != work.ConversationID || o.TriggerID != "nightly" || o.ResponsibilityID != duty.ID ||
		o.AssistantID != s.assistant.ID || o.ProjectID != s.crumble.ID || o.Outcome != "completed" || o.FinishedAt.IsZero() {
		t.Errorf("outcome = %+v", o)
	}
	if text := encode(t, view); strings.Contains(text, "private-") {
		t.Errorf("today exposes private text: %s", text)
	}
	if len(gateway.requests()) != requests {
		t.Error("reading Today sent a model request")
	}

	if err = client.AnswerUserQuestion(ctx, question.ID, runtime.UserAnswer{Custom: "Tuesday"}); err != nil {
		t.Fatal(err)
	}
	if view = readToday(t, client); len(view.Decisions) != 0 {
		t.Errorf("answered decision remains: %+v", view.Decisions)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if _, err = live.finish(t, gate); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		view = readToday(t, runtime.New(runtime.Options{DataDir: s.data}))
		if len(view.Active) != 0 || len(view.Outcomes) != 3 {
			t.Fatalf("after finishing: %+v", view)
		}
		seen := map[string]bool{}
		for i, row := range view.Outcomes {
			if seen[row.RunID] || i > 0 && row.FinishedAt.After(view.Outcomes[i-1].FinishedAt) {
				t.Errorf("outcomes repeat or are out of order: %+v", view.Outcomes)
			}
			seen[row.RunID] = true
		}
		if !seen[work.RunID] || !seen[running.RunID] || !seen[question.RunID] {
			t.Errorf("outcomes = %+v", view.Outcomes)
		}
	}
}

func TestReadTodayKeepsSevenDaysAndFiftyOutcomes(t *testing.T) {
	clock := &vclock{now: time.Now()}
	rt, _, data := host(t, runtime.Seams{Now: clock.Now})
	gateway := newScripted(t, lifeStep(lifeNewGate()))
	_, first := lifeComplete(t, rt, runtime.Request{Prompt: "say hi", Model: gateway.model()})
	finished := readToday(t, rt).Outcomes[0].FinishedAt
	clock.set(finished.Add(7 * 24 * time.Hour))
	if got := readToday(t, rt).Outcomes; len(got) != 1 || got[0].RunID != first.RunID {
		t.Fatalf("outcomes at seven days = %+v", got)
	}
	clock.set(finished.Add(7*24*time.Hour + time.Nanosecond))
	if got := readToday(t, rt).Outcomes; len(got) != 0 {
		t.Fatalf("outcomes after seven days = %+v", got)
	}
	clock.set(finished.Add(time.Hour))
	_, err := todayDB(t, data).ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 55)
INSERT INTO runs (id, conversation_id, seq, started_at, finished_at, outcome)
SELECT 'extra-' || i, ?, 100 + i, ?, ? + i, 'failed' FROM n`, first.ConversationID, finished.UnixNano(), finished.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	got := readToday(t, rt).Outcomes
	if len(got) != 50 || got[0].RunID != "extra-55" || got[49].RunID != "extra-6" || got[0].Outcome != "failed" {
		t.Fatalf("capped outcomes = %d rows, %+v", len(got), got)
	}
	if _, err = todayDB(t, data).ExecContext(t.Context(), `INSERT INTO runs (id, conversation_id, seq, started_at) VALUES ('dead', ?, 200, ?)`,
		first.ConversationID, finished.Add(time.Minute).UnixNano()); err != nil {
		t.Fatal(err)
	}
	got = readToday(t, rt).Outcomes
	if len(got) != 50 || got[0].RunID != "dead" || got[49].RunID != "extra-7" {
		t.Fatalf("capped outcomes with a dead run = %d rows, %+v", len(got), got)
	}
}

func TestReadTodayShowsDeadWorkAsEndedAndItsQuestionAsUnanswerable(t *testing.T) {
	crashed, workspace, data := host(t, runtime.Seams{Barrier: func(name string) {
		if name == "after-intent" {
			panic(lifeCrash{})
		}
	}})
	gateway := newScripted(t, func(int, wire.Request) string {
		return calls(callBlock("l", "list", `{"path":"."}`))
	})
	var seen events
	func() {
		defer func() {
			if r := recover(); r != (lifeCrash{}) {
				t.Fatalf("recovered %v, want the crash", r)
			}
		}()
		_, _ = crashed.Run(deadline(t), runtime.Request{Prompt: "list files", Model: gateway.model()}, seen.observe)
	}()
	run := seen.accepted(t)
	client := reopen(data, workspace)
	view := readToday(t, client)
	if len(view.Active) != 0 || len(view.Decisions) != 0 || len(view.Outcomes) != 1 || view.Outcomes[0].RunID != run.RunID ||
		view.Outcomes[0].Outcome != runtime.OutcomeUnfinished {
		t.Fatalf("dead run = %+v", view)
	}

	db := todayDB(t, data)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO user_questions (id, run_id, origin, payload) VALUES ('question', ?1, ?2, json_object('question', 'Continue?', 'conversation_id', ?2, 'run_id', ?1))`, run.RunID, run.ConversationID); err != nil {
		t.Fatal(err)
	}
	view = readToday(t, client)
	if len(view.Outcomes) != 0 || len(view.Active) != 0 || len(view.Decisions) != 1 || view.Decisions[0].ID != "question" || view.Decisions[0].Answerable {
		t.Fatalf("dead question = %+v", view)
	}

	if err := client.Recover(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	view = readToday(t, client)
	if len(view.Decisions) != 0 || len(view.Outcomes) != 1 || view.Outcomes[0].Outcome != "interrupted" {
		t.Fatalf("recovered question = %+v", view)
	}
}

func TestReadTodayNamesTheFailingSourceAndKeepsOtherSections(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	gate := lifeNewGate()
	gateway := newScripted(t, lifeStep(gate))
	_, finished := lifeComplete(t, rt, runtime.Request{Prompt: "say hi", Model: gateway.model()})
	other := reopen(data, t.TempDir())
	live := lifeStart(t, other, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, gate)
	run := live.seen.accepted(t)
	db := todayDB(t, data)
	if _, err := db.ExecContext(t.Context(), `INSERT INTO user_questions (id, run_id, origin, payload) VALUES ('bad', ?, ?, 'secret-garbage')`, run.RunID, run.ConversationID); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		view, err := rt.ReadToday(t.Context())
		if err != nil || len(view.Errors) != 1 || view.Errors[0].Source != "decisions" || strings.Contains(encode(t, view), "secret-garbage") {
			t.Fatalf("today = %+v, %v", view, err)
		}
		if len(view.Active) != 1 || view.Active[0].RunID != run.RunID || len(view.Outcomes) != 1 || view.Outcomes[0].RunID != finished.RunID {
			t.Errorf("other sections = %+v", view)
		}
	}
	check()
	if _, err := db.ExecContext(t.Context(), `DROP TABLE user_questions`); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestReadTodayOmitsSubagentsAndAutomaticReports(t *testing.T) {
	s := setupTwoProjects(t)
	gateway := workGateway(t, func(last string, _ wire.Request) string {
		if strings.Contains(last, "Investigate") {
			return calls(startWork("a", s.crumble.ID, "check memory"))
		}
		return answer("Started.")
	})
	var seen events
	if _, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, "Investigate", runtime.AgentRunOptions{Model: gateway.model(), Observe: seen.observe}); err != nil {
		t.Fatal(err)
	}
	view := readToday(t, s.chat)
	if len(view.Outcomes) != 2 {
		t.Fatalf("outcomes = %+v, want the chat turn and its work without the report turn", view.Outcomes)
	}
	work, chat := view.Outcomes[0], view.Outcomes[1]
	if work.ProjectID != s.crumble.ID || work.AssistantID != s.assistant.ID || work.Title != "Untitled conversation" ||
		chat.AssistantID != s.assistant.ID || chat.Project != "" || chat.ProjectID != "" {
		t.Errorf("work = %+v\nchat = %+v", work, chat)
	}

	parent, _, _ := host(t, runtime.Seams{})
	delegating := newScripted(t, func(n int, req wire.Request) string {
		switch {
		case n == 0:
			return calls(callBlock("d", "delegate", `{"brief":"child task"}`))
		case strings.Contains(lastText(req), "child task"):
			return answer("child done")
		}
		return answer("parent done")
	})
	_, root := lifeComplete(t, parent, runtime.Request{Prompt: "delegate it", Model: delegating.model()})
	if got := readToday(t, parent).Outcomes; len(got) != 1 || got[0].RunID != root.RunID {
		t.Errorf("delegating outcomes = %+v, want only %s", got, root.RunID)
	}
}

func TestReadTodayOmitsSideQuestions(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gate := lifeNewGate()
	gateway := newScripted(t, lifeStep(gate))
	live := lifeStart(t, rt, runtime.Request{Prompt: lifeHold, Model: gateway.model()}, gate)
	run := live.seen.accepted(t)
	lifeComplete(t, rt, runtime.Request{Prompt: "how far", Model: gateway.model(), AskDuring: run.RunID})
	view := readToday(t, rt)
	if len(view.Active) != 1 || view.Active[0].RunID != run.RunID || len(view.Outcomes) != 0 {
		t.Errorf("today = %+v, want only the live run", view)
	}
}

func TestReadTodayNeverReportsAFinishingRunAsDead(t *testing.T) {
	rt, _, data := host(t, runtime.Seams{})
	gateway := newScripted(t, lifeStep(lifeNewGate()))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 12 {
			if _, err := rt.Run(t.Context(), runtime.Request{Prompt: "say hi", Model: gateway.model()}, nil); err != nil {
				t.Error(err)
			}
		}
	}()
	defer func() { <-done }()
	client := runtime.New(runtime.Options{DataDir: data})
	for {
		view := readToday(t, client)
		seen := map[string]bool{}
		for _, row := range view.Active {
			seen[row.RunID] = true
		}
		for _, row := range view.Outcomes {
			if seen[row.RunID] || row.Outcome != "completed" {
				t.Fatalf("today = %+v", view)
			}
			seen[row.RunID] = true
		}
		select {
		case <-done:
			if got := len(readToday(t, client).Outcomes); got != 12 {
				t.Fatalf("outcomes = %d, want 12", got)
			}
			return
		default:
		}
	}
}

func TestTodayKeepsPromptTextOutOfUnnamedRows(t *testing.T) {
	rt, _, _ := host(t, runtime.Seams{})
	gateway := newScripted(t, func(int, wire.Request) string { return answer("done") })
	lifeComplete(t, rt, runtime.Request{Prompt: "private-first-line", Model: gateway.model()})
	lifeComplete(t, rt, runtime.Request{Name: "Public title", Prompt: "private-second-line", Model: gateway.model()})
	view := readToday(t, rt)
	if len(view.Outcomes) != 2 || strings.Contains(encode(t, view), "private-") || !strings.Contains(encode(t, view), "Public title") {
		t.Fatalf("expected saved names but no prompt text: %+v", view.Outcomes)
	}
}

func TestTodayShowsOneOutcomeForRedeliveredBuildEvent(t *testing.T) {
	rt, dir, data := host(t, runtime.Seams{})
	r := assign(t, rt, createAssistant(t, rt, "ada").ID, "investigate failed builds")
	addEventRule(t, rt, r.ID, "")
	gateway := newScripted(t, func(int, wire.Request) string { return answer("investigated") })
	event := buildFailed("ci-123", "lint failed")
	d := deliver(t, rt, gateway, event)
	deliver(t, rt, gateway, event)
	for range 2 {
		view := readToday(t, reopen(data, dir))
		if len(view.Outcomes) != 1 || view.Outcomes[0].RunID != d.RunID || view.Outcomes[0].ConversationID != d.ConversationID || view.Outcomes[0].TriggerID != d.TriggerID || len(gateway.requests()) != 1 {
			t.Fatalf("expected one attributed result without replay: %+v", view.Outcomes)
		}
	}
}
