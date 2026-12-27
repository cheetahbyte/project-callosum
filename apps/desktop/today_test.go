package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (w *window) records(name string) *recordPage {
	w.t.Helper()
	w.click("Open " + name)
	var p *recordPage
	w.until(name, func() bool {
		p = w.app.current.Peek().records
		return p != nil && p.title == name && !p.readAt.Peek().IsZero() && !p.loading.Peek()
	})
	return p
}

func (w *window) showsChat(id string) *chat {
	w.t.Helper()
	w.until("chat "+id, func() bool { return w.app.current.Peek().id.Peek() == id })
	return w.app.current.Peek()
}

func (f *fixture) today() runtime.TodayView {
	f.t.Helper()
	view, err := f.back.runtime(f.back.home).ReadToday(f.t.Context())
	if err != nil {
		f.t.Fatal(err)
	}
	return view
}

func TestTodayOpensAWaitingQuestionAndLeavesItAfterTheAnswer(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	first := f.askedInCallo()
	first.Close()

	w := f.open()
	w.click("Message")
	w.Type("An unsent draft")
	w.records(todayName)
	w.shows("Which release window?")
	w.snapshot("today")
	question := f.today().Decisions[0]
	w.click("Which release window?, Waiting for your answer")
	c := w.showsChat(question.ConversationID)
	if c.assistant != question.AssistantID {
		t.Errorf("opened the chat of %q, want assistant %s", c.assistant, question.AssistantID)
	}
	w.click("Option Monday")
	w.click("Send answer")
	w.shows(`"option_id":"mon"`)
	w.records(todayName)
	w.shows("No decisions waiting")
	w.shows("Done")
	if got := w.app.blank.draft.Peek(); got != "An unsent draft" {
		t.Errorf("the draft became %q", got)
	}
}

func TestTodayPutsTheChosenQuestionFirst(t *testing.T) {
	a := newApp(t.Context(), &backend{}, &config{MenuBar: &menuBarConfig{}})
	c := newChat()
	c.id.Set("chat")
	a.takeQuestions([]runtime.UserQuestion{{ID: "one", ConversationID: "chat"}, {ID: "two", ConversationID: "chat"}, {ID: "three", ConversationID: "other"}})
	c.asked = "two"
	if got := a.questionsOf(c); len(got) != 2 || got[0].ID != "two" || got[1].ID != "one" {
		t.Errorf("questions of the chat: %v", got)
	}
}

func TestTodayFollowsWorkFromActiveToOutcomesWithoutAModelCall(t *testing.T) {
	f := newFixture(t)
	other := f.worktree("feature")
	release := f.hold()
	w := f.open()
	w.send("Keep going")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})
	run := w.app.current.Peek().live.Peek().runID
	id := w.app.current.Peek().id.Peek()
	w.Close()

	again := f.open()
	again.app.selectProject(other)
	again.records(todayName)
	active := again.app.current.Peek().records.sections[1].rows.Peek()
	if len(active) != 1 {
		t.Fatalf("active work: %+v", active)
	}
	again.click(active[0].title + ", " + active[0].note)
	c := again.showsChat(id)
	again.shows("Working for")
	if c.workspace != f.project || c.live.Peek().runID != run {
		t.Errorf("opened %s in %s", c.live.Peek().runID, c.workspace)
	}
	release()
	again.shows("Hello ada.")
	again.until("the end of the run", func() bool { return c.live.Peek() == nil })
	turns := len(f.soma.Turns())

	for range 2 {
		fresh := f.open()
		p := fresh.records(todayName)
		if active, outcomes := p.sections[1].rows.Peek(), p.sections[2].rows.Peek(); len(active) != 0 || len(outcomes) != 1 || outcomes[0].run != run {
			t.Fatalf("active %+v, outcomes %+v", active, outcomes)
		}
		fresh.click("Untitled conversation, Done")
		fresh.showsChat(id)
		fresh.shows("Hello ada.")
	}
	if n := len(f.soma.Turns()); n != turns {
		t.Errorf("reading sent %d model requests", n-turns)
	}
}

func TestTodayStaysPutWhenTheConversationIsGone(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("Greet me")
	w.finished()
	p := w.records(todayName)
	rows := p.sections[2].rows.Peek()
	gone := rows[0]
	gone.conversation = "removed"
	p.sections[2].rows.Set([]recordRow{gone})
	w.Frame()
	w.click("Untitled conversation, Done")
	w.shows("Conversation unavailable")
	if w.app.current.Peek().records != p {
		t.Error("an unavailable conversation was left for another chat")
	}
}

func TestTodayDropsAnOpeningAfterAnotherNavigation(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("Greet me")
	w.finished()
	p := w.records(todayName)
	row := p.sections[2].rows.Peek()[0]
	leave := map[string]func(){
		"new chat": w.app.newChat,
		"settings": func() { w.app.openSettings("general") },
	}
	for name, navigate := range leave {
		w.app.settings.Set("")
		w.Frame()
		w.records(todayName)
		w.app.openRecord(p, row)
		navigate()
		shown := w.app.current.Peek()
		settled := time.Now().Add(500 * time.Millisecond)
		w.until("the late read after "+name, func() bool {
			if w.app.current.Peek() != shown {
				t.Fatalf("%s was replaced by the late read", name)
			}
			return time.Now().After(settled)
		})
	}
}

func TestTodayKeepsItsLastListWhileTheRuntimeIsUnreachable(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	f.askedInCallo().Close()
	w := f.open()
	p := w.records(todayName)
	database := filepath.Join(f.home, "history.db")
	if err := os.Chmod(database, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(database, 0o600) })
	w.app.refresh()
	w.shows("Last read at " + p.readAt.Peek().Local().Format("15:04"))
	w.shows("Which release window?")
	w.click("Which release window?, Waiting for your answer")
	w.Frame()
	if w.app.current.Peek().records != p || p.opening.Peek() != "" {
		t.Error("a stale question can be opened for an answer")
	}
	if err := os.Chmod(database, 0o600); err != nil {
		t.Fatal(err)
	}
	w.until("the reconnected list", func() bool {
		w.Advance(recordRetry)
		return p.problem.Peek() == ""
	})
	if rows := p.sections[0].rows.Peek(); len(rows) != 1 {
		t.Errorf("decisions after reconnecting: %+v", rows)
	}
	w.click("Which release window?, Waiting for your answer")
	w.shows("Option Monday")
}

func (f *fixture) reporting(args map[string]string) {
	f.t.Helper()
	call, err := json.Marshal(args)
	if err != nil {
		f.t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	reported := false
	f.script = func(wire.StreamRequest) string {
		if reported {
			return `{"role":"assistant","blocks":[{"type":"text","text":"Reported."}],"stopReason":"stop"}`
		}
		reported = true
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"tool_call","callId":"f1","name":"report_feedback","args":%s}],"stopReason":"tool_calls"}`, call)
	}
}

func TestFeedbackOpensItsSessionAfterAReloadAndItsCheckoutIsGone(t *testing.T) {
	f := newFixture(t)
	linked := f.worktree("feature")
	f.reporting(map[string]string{"problem": "The tests time out", "workaround": "Ran them separately", "suggestion": "Raise the limit"})
	first := f.open()
	first.overview(f.project)
	first.click("New session in " + linked)
	first.send("Run the tests")
	id := first.finished()
	first.Close()
	f.git("worktree", "remove", "--force", linked)

	w := f.open()
	w.records(feedbackName)
	for _, text := range []string{"The tests time out", "Workaround: Ran them separately", "Suggestion: Raise the limit"} {
		w.shows(text)
	}
	w.snapshot("feedback")
	w.click("The tests time out, Agent blocked")
	c := w.showsChat(id)
	w.shows("Reported.")
	w.shows("feature · unavailable")
	w.send("Do not run here")
	w.until("the refusal", func() bool { return strings.Contains(c.problem.Peek(), "Nothing was sent") })
}

func TestFeedbackWithoutItsSessionCannotBeOpened(t *testing.T) {
	view := feedbackRecords(runtime.FeedbackView{Entries: []runtime.FeedbackItem{{ID: "f", Kind: "user", Problem: "Lost my place", ConversationID: "gone"}}})
	row := view.rows[0][0]
	if row.note != "Session unavailable" || !row.blocked || row.title != "Lost my place" || !strings.HasPrefix(row.detail, "User blocked") {
		t.Errorf("entry: %+v", row)
	}
}

func TestTodayOpensAnEarlierRunAtItsTurn(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	long := strings.Repeat("A long line of the first message\n", 60)
	for i, prompt := range []string{long, long, long} {
		c := w.app.current.Peek()
		c.draft.Set(prompt)
		w.app.submit(c)
		w.until("the end of the run", func() bool { return len(c.turns.Peek()) == i+1 && c.live.Peek() == nil })
	}
	w.Close()
	again := f.open()
	p := again.records(todayName)
	rows := p.sections[2].rows.Peek()
	if len(rows) != 3 {
		t.Fatalf("outcomes: %+v", rows)
	}
	again.app.openRecord(p, rows[1])
	again.showsChat(rows[1].conversation)
	steady := 0
	again.until("the middle turn to stay at the top", func() bool {
		steady++
		if len(again.app.current.Peek().turns.Peek()) != 3 {
			steady = 0
		} else if first, _ := again.app.list.Visible(); first != 1 {
			steady = 0
		}
		return steady > 30
	})
}

func TestTodaySaysThatAnAnsweredQuestionNoLongerWaits(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	f.askedInCallo().Close()
	w := f.open()
	p := w.records(todayName)
	if err := f.back.answer(t.Context(), f.today().Decisions[0].ID, runtime.UserAnswer{OptionID: "mon"}); err != nil {
		t.Fatal(err)
	}
	w.click("Which release window?, Waiting for your answer")
	w.shows("This question no longer waits for an answer")
	if w.app.current.Peek().records != p {
		t.Error("an answered question was opened")
	}
}

func TestTodayMarksDeadQuestionsQuietRunsAndFailedSources(t *testing.T) {
	now := time.Now()
	view := todayRecords(runtime.TodayView{
		ReadAt:    now,
		Decisions: []runtime.TodayDecision{{ID: "q", Question: "Merge?"}},
		Active:    []runtime.TodayActive{{StartedAt: now.Add(-20 * time.Minute), LastActivityAt: now.Add(-12 * time.Minute), Tool: "shell"}},
		Errors:    []runtime.TodayError{{Source: "outcomes", Message: "disk error"}},
	})
	if row := view.rows[0][0]; row.question != "" || row.note != "Can't be answered: its work ended" {
		t.Errorf("dead question: %+v", row)
	}
	if note := view.rows[1][0].note; note != "Running a command · 20m 0s · may be stalled, quiet for 12m 0s" {
		t.Errorf("quiet run: %s", note)
	}
	if view.problems[0] != "" || view.problems[1] != "" || view.problems[2] != "Could not read all outcomes: disk error" {
		t.Errorf("problems: %q", view.problems)
	}
}

func TestFeedbackFiltersByExactWorkspace(t *testing.T) {
	f := newFixture(t)
	linked := f.worktree("second")
	w := f.open()
	for _, path := range []string{linked, f.project} {
		f.reporting(map[string]string{"problem": "Blocked in " + path})
		w.overview(f.project)
		w.click("New session in " + path)
		w.send("Run the tests")
		w.finished()
	}
	w.records(feedbackName)
	w.shows("Blocked in " + linked)
	w.shows("Blocked in " + f.project)
	w.click("Filter by workspace")
	w.click("Only feedback from " + linked)
	w.shows("All workspaces")
	if w.HasText("Blocked in "+f.project) || !w.HasText("Blocked in "+linked) {
		t.Fatal("wrong workspace filter")
	}
	w.click("All workspaces")
	w.shows("Blocked in " + f.project)
}

func TestTodayAnswerButtonOpensTheWaitingQuestion(t *testing.T) {
	f := newFixture(t)
	f.asking()
	f.assistant()
	f.askedInCallo().Close()
	w := f.open()
	w.records(todayName)
	question := f.today().Decisions[0]
	w.click("Answer Which release window?")
	w.showsChat(question.ConversationID)
	w.shows("Option Monday")
}

func TestTodayOffersNoAnswerForAQuestionWhoseWorkEnded(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	p := w.records(todayName)
	p.take(todayRecords(runtime.TodayView{ReadAt: time.Now(), Decisions: []runtime.TodayDecision{{ID: "q", Question: "Merge?"}}}))
	w.shows("Can't be answered: its work ended")
	if w.HasText("Answer Merge?") {
		t.Error("a dead question offers an answer")
	}
}

func TestTodayFoldsALongListOfOutcomes(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	p := w.records(todayName)
	now := time.Now()
	view := runtime.TodayView{ReadAt: now}
	for i := range recordFold + 2 {
		view.Outcomes = append(view.Outcomes, runtime.TodayOutcome{
			TodayItem: runtime.TodayItem{RunID: fmt.Sprint(i), Title: fmt.Sprintf("Session %d.", i)}, Outcome: outcomeCompleted, FinishedAt: now,
		})
	}
	p.take(todayRecords(view))
	w.shows(fmt.Sprintf("Session %d.", recordFold-1))
	if w.HasText(fmt.Sprintf("Session %d.", recordFold)) {
		t.Error("the long list is not folded")
	}
	w.click("Show 2 more")
	w.shows(fmt.Sprintf("Session %d.", recordFold+1))
	if w.HasText("Show 2 more") {
		t.Error("the whole list still offers more")
	}
}

func TestFeedbackNamesItsSessionAndBranchInsteadOfTheFolder(t *testing.T) {
	f := newFixture(t)
	created, err := f.back.runtime(f.project).CreateNamedWorkspace(t.Context(), "HEAD", "feat/export")
	if err != nil {
		t.Fatal(err)
	}
	f.serve(created.Path)
	f.reporting(map[string]string{"problem": "The export format is undecided"})
	request := runtime.Request{Prompt: "Compare the formats", Name: "Review the export draft"}
	if _, err = f.back.runtime(created.Path).Run(t.Context(), request, nil); err != nil {
		t.Fatal(err)
	}
	w := f.open()
	w.records(feedbackName)
	w.shows("Review the export draft")
	w.shows(filepath.Base(f.project) + " · feat/export")
	if folder := filepath.Base(created.Path); w.HasText(folder) {
		t.Errorf("the folder %s is shown: %q", folder, w.Texts())
	}
	if w.HasText("Filter by workspace") {
		t.Error("one workspace needs no filter")
	}
}
