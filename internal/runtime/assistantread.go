package runtime

import (
	"context"
	"errors"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

type (
	AssistantsView struct {
		Version    int             `json:"version"`
		Assistants []AssistantItem `json:"assistants"`
	}
	AssistantItem struct {
		ID      string     `json:"id"`
		Name    string     `json:"name"`
		Created time.Time  `json:"created"`
		Avatar  AvatarItem `json:"avatar"`
		// Projects are the current associations in a list. It is nil in a
		// detail, which has its own, and from a runtime that predates it.
		Projects []AssistantProjectItem `json:"projects,omitzero"`
	}
	AvatarItem struct {
		Shape    string `json:"shape"`
		Material string `json:"material"`
		Color    string `json:"color"`
		Chosen   bool   `json:"chosen"`
		Problem  string `json:"problem,omitempty"`
		*history.CustomAvatar
	}

	AssistantDetailView struct {
		Version          int                    `json:"version"`
		Assistant        AssistantItem          `json:"assistant"`
		Memory           MemoryItem             `json:"memory"`
		Responsibilities []ResponsibilityItem   `json:"responsibilities"`
		Projects         []AssistantProjectItem `json:"projects"`
	}
	AssistantProjectItem struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Workspace string `json:"workspace"`
	}
	ResponsibilityItem struct {
		ID        string        `json:"id"`
		Workspace string        `json:"workspace"`
		Objective string        `json:"objective"`
		Created   time.Time     `json:"created"`
		Ended     *time.Time    `json:"ended"`
		Work      []TriggerItem `json:"work"`
	}
	MemoryItem struct {
		Text     string `json:"text"`
		Path     string `json:"path"`
		Problem  string `json:"problem"`
		Revision string `json:"revision,omitempty"`
	}
	TriggerItem struct {
		ID             string    `json:"id"`
		Triggered      time.Time `json:"triggered"`
		RunID          string    `json:"run_id"`
		ConversationID string    `json:"conversation_id"`
		Outcome        string    `json:"outcome"`
		Live           bool      `json:"live"`
	}
)

func (rt *Runtime) ReadAssistants(ctx context.Context) (AssistantsView, error) {
	rows, err := rt.Assistants(ctx)
	if err != nil {
		return AssistantsView{}, err
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return AssistantsView{}, err
	}
	defer func() { _ = store.Close() }()
	view := AssistantsView{Version: ReadVersion, Assistants: make([]AssistantItem, len(rows))}
	for i, a := range rows {
		projects, err := store.AssistantProjects(ctx, a.ID)
		if err != nil && !errors.Is(err, ErrAssistantArchived) {
			return AssistantsView{}, err
		}
		view.Assistants[i] = AssistantItem{ID: a.ID, Name: a.Name, Created: a.CreatedAt.UTC(), Avatar: assistantAvatar(ctx, store, a.ID), Projects: projectItems(projects)}
	}
	return view, nil
}

func (rt *Runtime) ReadAssistant(ctx context.Context, name string) (AssistantDetailView, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return AssistantDetailView{}, err
	}
	v, err := rt.InspectAssistant(ctx, a.ID)
	if err != nil {
		return AssistantDetailView{}, err
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return AssistantDetailView{}, err
	}
	defer func() { _ = store.Close() }()
	view := AssistantDetailView{
		Version:          ReadVersion,
		Assistant:        AssistantItem{ID: v.Assistant.ID, Name: v.Assistant.Name, Created: v.Assistant.CreatedAt.UTC(), Avatar: assistantAvatar(ctx, store, v.Assistant.ID)},
		Memory:           MemoryItem{Text: v.Memory, Path: v.MemoryPath, Problem: v.MemoryProblem},
		Responsibilities: make([]ResponsibilityItem, len(v.Responsibilities)),
	}
	if v.MemoryProblem == "" {
		view.Memory.Revision = history.MemoryRevision(v.Memory)
	}
	projects, err := rt.assistantProjects(ctx, a.ID)
	if err != nil && !errors.Is(err, ErrAssistantArchived) {
		return AssistantDetailView{}, err
	}
	view.Projects = projectItems(projects)
	for i, r := range v.Responsibilities {
		item := ResponsibilityItem{
			ID: r.ID, Workspace: r.Workspace, Objective: r.Objective, Created: r.CreatedAt.UTC(),
			Work: make([]TriggerItem, len(r.Work)),
		}
		if r.Ended() {
			at := r.EndedAt.UTC()
			item.Ended = &at
		}
		for j, w := range r.Work {
			outcome := w.Outcome
			if w.RunID == "" {
				outcome = "not_accepted"
			}
			item.Work[j] = TriggerItem{ID: w.ID, Triggered: w.TriggeredAt.UTC(), RunID: w.RunID, ConversationID: w.ConversationID, Outcome: outcome, Live: w.Live}
		}
		view.Responsibilities[i] = item
	}
	return view, nil
}

func projectItems(projects []history.AssistantProject) []AssistantProjectItem {
	items := make([]AssistantProjectItem, len(projects))
	for i, p := range projects {
		items[i] = AssistantProjectItem{ID: p.ID, Name: p.Name, Workspace: p.Workspace}
	}
	return items
}

func (rt *Runtime) assistantProjects(ctx context.Context, assistantID string) ([]history.AssistantProject, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = store.Close() }()
	return store.AssistantProjects(ctx, assistantID)
}
