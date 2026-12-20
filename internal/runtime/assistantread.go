package runtime

import (
	"context"
	"time"
)

// Client read views of persistent assistants (spec 0021), for a client
// that is not written in Go. Like the views of saved work they are built
// from the records InspectAssistant and Assistants return and add no
// policy; they start nothing and contact no model. Memory text is what the
// user told the assistant to remember; a forgotten entry has no text.
type (
	// AssistantsView lists the assistants of the data directory by name.
	AssistantsView struct {
		Version    int             `json:"version"`
		Assistants []AssistantItem `json:"assistants"`
	}
	// AssistantItem is one assistant.
	AssistantItem struct {
		ID      string    `json:"id"`
		Name    string    `json:"name"`
		Created time.Time `json:"created"`
	}

	// AssistantDetailView is everything recorded about one assistant.
	// Responsibilities of every workspace are listed, each with its
	// workspace: only one assigned in a workspace can be triggered there.
	AssistantDetailView struct {
		Version          int                  `json:"version"`
		Assistant        AssistantItem        `json:"assistant"`
		Memory           []MemoryItem         `json:"memory"` // scoped to the assistant
		Responsibilities []ResponsibilityItem `json:"responsibilities"`
	}
	// ResponsibilityItem is a responsibility with the memory scoped to it
	// and the work it started. Ended is null while it is active.
	ResponsibilityItem struct {
		ID        string        `json:"id"`
		Workspace string        `json:"workspace"`
		Objective string        `json:"objective"`
		Created   time.Time     `json:"created"`
		Ended     *time.Time    `json:"ended"`
		Memory    []MemoryItem  `json:"memory"`
		Work      []TriggerItem `json:"work"`
	}
	// MemoryItem is a memory entry. Text is empty and Forgotten set for a
	// tombstone.
	MemoryItem struct {
		ID        string     `json:"id"`
		Text      string     `json:"text"`
		Created   time.Time  `json:"created"`
		Forgotten *time.Time `json:"forgotten"`
	}
	// TriggerItem is one trigger. RunID and ConversationID are empty and
	// Outcome is "not_accepted" while no run was accepted for the trigger.
	TriggerItem struct {
		ID             string    `json:"id"`
		Triggered      time.Time `json:"triggered"`
		RunID          string    `json:"run_id"`
		ConversationID string    `json:"conversation_id"`
		Outcome        string    `json:"outcome"`
		Live           bool      `json:"live"`
	}
)

// ReadAssistants is Assistants as a client read view.
func (rt *Runtime) ReadAssistants(ctx context.Context) (AssistantsView, error) {
	rows, err := rt.Assistants(ctx)
	if err != nil {
		return AssistantsView{}, err
	}
	view := AssistantsView{Version: ReadVersion, Assistants: make([]AssistantItem, len(rows))}
	for i, a := range rows {
		view.Assistants[i] = AssistantItem{ID: a.ID, Name: a.Name, Created: a.CreatedAt.UTC()}
	}
	return view, nil
}

// ReadAssistant is InspectAssistant of the assistant called name as a
// client read view.
func (rt *Runtime) ReadAssistant(ctx context.Context, name string) (AssistantDetailView, error) {
	a, err := rt.AssistantByName(ctx, name)
	if err != nil {
		return AssistantDetailView{}, err
	}
	v, err := rt.InspectAssistant(ctx, a.ID)
	if err != nil {
		return AssistantDetailView{}, err
	}
	view := AssistantDetailView{
		Version:          ReadVersion,
		Assistant:        AssistantItem{ID: v.Assistant.ID, Name: v.Assistant.Name, Created: v.Assistant.CreatedAt.UTC()},
		Memory:           memoryItems(v.Memory),
		Responsibilities: make([]ResponsibilityItem, len(v.Responsibilities)),
	}
	for i, r := range v.Responsibilities {
		item := ResponsibilityItem{
			ID: r.ID, Workspace: r.Workspace, Objective: r.Objective, Created: r.CreatedAt.UTC(),
			Memory: memoryItems(r.Memory), Work: make([]TriggerItem, len(r.Work)),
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

func memoryItems(entries []Memory) []MemoryItem {
	items := make([]MemoryItem, len(entries))
	for i, m := range entries {
		items[i] = MemoryItem{ID: m.ID, Text: m.Text, Created: m.CreatedAt.UTC()}
		if m.Forgotten() {
			at := m.ForgottenAt.UTC()
			items[i].Forgotten = &at
		}
	}
	return items
}
