package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

const (
	todayOutcomeAge   = 7 * 24 * time.Hour
	maxTodayOutcomes  = 50
	todayDecisions    = "decisions"
	todayActive       = "active"
	todayOutcomesName = "outcomes"
)

type (
	// TodayView is the recorded work of every local project that needs an
	// answer, is running or ended recently, newest first in each section.
	TodayView struct {
		Version   int             `json:"version"`
		ReadAt    time.Time       `json:"read_at"`
		Decisions []TodayDecision `json:"decisions"`
		Active    []TodayActive   `json:"active"`
		Outcomes  []TodayOutcome  `json:"outcomes"`
		// Errors names the sections that are incomplete.
		Errors []TodayError `json:"errors,omitempty"`
	}
	// TodayItem identifies a run and the exact conversation it belongs to.
	TodayItem struct {
		RunID            string `json:"run_id"`
		ConversationID   string `json:"conversation_id"`
		Workspace        string `json:"workspace"`
		Title            string `json:"title"`
		AssistantID      string `json:"assistant_id,omitempty"`
		Assistant        string `json:"assistant,omitempty"`
		ProjectID        string `json:"project_id,omitempty"`
		Project          string `json:"project,omitempty"`
		ResponsibilityID string `json:"responsibility_id,omitempty"`
		TriggerID        string `json:"trigger_id,omitempty"`
	}
	// TodayDecision is an unanswered question. ConversationID is the chat
	// that shows it. A question whose owner died is not Answerable.
	TodayDecision struct {
		TodayItem
		ID                   string           `json:"id"`
		CodingConversationID string           `json:"coding_conversation_id,omitempty"`
		Question             string           `json:"question"`
		Options              []QuestionOption `json:"options"`
		Recommended          string           `json:"recommended,omitempty"`
		Reason               string           `json:"reason,omitempty"`
		WaitingSince         time.Time        `json:"waiting_since"`
		Answerable           bool             `json:"answerable"`
	}
	// TodayActive is a live run. Tool names its unsettled operation, if any.
	TodayActive struct {
		TodayItem
		StartedAt      time.Time `json:"started_at"`
		LastActivityAt time.Time `json:"last_activity_at"`
		Tool           string    `json:"tool,omitempty"`
	}
	// TodayOutcome is an ended run. Outcome is "unfinished" and FinishedAt
	// its last recorded activity when its owner died without a record.
	TodayOutcome struct {
		TodayItem
		Outcome    string    `json:"outcome"`
		StartedAt  time.Time `json:"started_at"`
		FinishedAt time.Time `json:"finished_at"`
	}
	// TodayError reports a section that could not be read completely.
	TodayError struct {
		Source  string `json:"source"`
		Message string `json:"message"`
	}
)

// ReadToday combines the work of all projects in this runtime. It needs no
// workspace, sends no model request and changes no work.
func (rt *Runtime) ReadToday(ctx context.Context) (TodayView, error) {
	now := rt.clock()()
	since := now.Add(-todayOutcomeAge)
	view := TodayView{
		Version: ReadVersion, ReadAt: now.UTC(),
		Decisions: []TodayDecision{}, Active: []TodayActive{}, Outcomes: []TodayOutcome{},
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return view, err
	}
	defer func() { _ = store.Close() }()
	today, err := store.Today(ctx, since, maxTodayOutcomes)
	if err != nil {
		return view, err
	}
	view.fail(todayDecisions, today.QuestionsErr)
	view.fail(todayActive, today.OpenErr)
	view.fail(todayOutcomesName, today.EndedErr)

	asking := view.addDecisions(today.Questions)
	for _, r := range today.Open {
		switch {
		case asking[r.RunID]:
		case r.Live:
			view.Active = append(view.Active, TodayActive{
				TodayItem: todayItem(r), StartedAt: r.StartedAt.UTC(), LastActivityAt: r.LastActivityAt.UTC(), Tool: r.Tool,
			})
		case !r.LastActivityAt.Before(since):
			view.addOutcome(r, r.LastActivityAt)
		}
	}
	for _, r := range today.Ended {
		view.addOutcome(r, r.EndedAt)
	}
	view.sort()
	view.nameProjects(ctx, today)
	return view, ctx.Err()
}

func (v *TodayView) fail(source string, err error) {
	if err != nil {
		v.Errors = append(v.Errors, TodayError{Source: source, Message: err.Error()})
	}
}

func (v *TodayView) addDecisions(questions []history.TodayQuestion) map[string]bool {
	asking := map[string]bool{}
	for _, row := range questions {
		var q UserQuestion
		if json.Unmarshal([]byte(row.Payload), &q) != nil {
			v.fail(todayDecisions, errors.New("question "+row.ID+" is unreadable"))
			continue
		}
		item := todayItem(row.Run)
		item.ConversationID = cmp.Or(q.ConversationID, item.ConversationID)
		v.Decisions = append(v.Decisions, TodayDecision{
			TodayItem: item, ID: row.ID, CodingConversationID: q.CodingConversationID,
			Question: q.Question, Options: append([]QuestionOption{}, q.Options...), Recommended: q.Recommended, Reason: q.Reason,
			WaitingSince: row.Run.LastActivityAt.UTC(), Answerable: row.Run.Live,
		})
		asking[row.Run.RunID] = true
	}
	return asking
}

func (v *TodayView) addOutcome(r history.TodayRun, ended time.Time) {
	v.Outcomes = append(v.Outcomes, TodayOutcome{
		TodayItem: todayItem(r), Outcome: r.Outcome, StartedAt: r.StartedAt.UTC(), FinishedAt: ended.UTC(),
	})
}

func (v *TodayView) sort() {
	slices.SortFunc(v.Decisions, func(a, b TodayDecision) int {
		return cmp.Or(b.WaitingSince.Compare(a.WaitingSince), cmp.Compare(a.ID, b.ID))
	})
	slices.SortFunc(v.Active, func(a, b TodayActive) int {
		return cmp.Or(b.StartedAt.Compare(a.StartedAt), cmp.Compare(a.RunID, b.RunID))
	})
	slices.SortFunc(v.Outcomes, func(a, b TodayOutcome) int {
		return cmp.Or(b.FinishedAt.Compare(a.FinishedAt), cmp.Compare(a.RunID, b.RunID))
	})
	v.Outcomes = v.Outcomes[:min(len(v.Outcomes), maxTodayOutcomes)]
}

func (v *TodayView) nameProjects(ctx context.Context, today history.Today) {
	mainChats := map[string]bool{}
	note := func(r history.TodayRun) {
		if r.MainChat {
			mainChats[r.Workspace] = true
		}
	}
	for _, q := range today.Questions {
		note(q.Run)
	}
	for _, r := range slices.Concat(today.Open, today.Ended) {
		note(r)
	}
	var unnamed []*TodayItem
	var threads []ProjectThreadItem
	add := func(item *TodayItem) {
		if item.Project == "" && !mainChats[item.Workspace] {
			unnamed = append(unnamed, item)
			threads = append(threads, ProjectThreadItem{ThreadItem: ThreadItem{Workspace: item.Workspace}})
		}
	}
	for i := range v.Decisions {
		add(&v.Decisions[i].TodayItem)
	}
	for i := range v.Active {
		add(&v.Active[i].TodayItem)
	}
	for i := range v.Outcomes {
		add(&v.Outcomes[i].TodayItem)
	}
	names := projectNames(ctx, threads)
	for _, item := range unnamed {
		item.Project = names[item.Workspace]
	}
}

func todayItem(r history.TodayRun) TodayItem {
	return TodayItem{
		RunID: r.RunID, ConversationID: r.ConversationID, Workspace: r.Workspace, Title: cmp.Or(r.Title, "Untitled conversation"),
		AssistantID: r.AssistantID, Assistant: r.AssistantName, ProjectID: r.ProjectID, Project: r.ProjectName,
		ResponsibilityID: r.ResponsibilityID, TriggerID: r.TriggerID,
	}
}
