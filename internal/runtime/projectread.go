package runtime

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

// Client read views of project agency (spec 0036), versioned with
// ReadVersion like the other client read views. They hold IDs, names,
// states and outcomes only: no prompts, answers or memory text.
type (
	// ProjectsView lists the projects of the data directory by name.
	ProjectsView struct {
		Version  int           `json:"version"`
		Projects []ProjectItem `json:"projects"`
	}
	// ProjectItem is a project.
	ProjectItem struct {
		ID        string    `json:"id"`
		Name      string    `json:"name"`
		CreatedAt time.Time `json:"created_at"`
	}

	// ProjectReadView is one project with its workspaces and agents.
	ProjectReadView struct {
		Version    int             `json:"version"`
		Project    ProjectItem     `json:"project"`
		Workspaces []WorkspaceItem `json:"workspaces"`
		Agents     []AgentItem     `json:"agents"`
	}
	// WorkspaceItem is a workspace attached to the project.
	WorkspaceItem struct {
		Path       string    `json:"path"`
		AttachedAt time.Time `json:"attached_at"`
	}
	// AgentItem is a project agent by its latest association. State is
	// "associated" or "removed"; RemovedAt is nil while associated.
	AgentItem struct {
		AssistantID string     `json:"assistant_id"`
		Name        string     `json:"name"`
		State       string     `json:"state"`
		AddedAt     time.Time  `json:"added_at"`
		RemovedAt   *time.Time `json:"removed_at"`
		Work        []WorkItem `json:"work"`
	}
	// WorkItem is an assignment or takeover. ConversationID is empty for
	// an assignment whose run was never accepted; FromRunID is the latest
	// run of a taken-over conversation at the takeover. Responsible tells
	// whether the agent is still responsible for the conversation's next
	// step.
	WorkItem struct {
		ID             string         `json:"id"`
		Kind           string         `json:"kind"` // assignment or takeover
		Workspace      string         `json:"workspace"`
		ConversationID string         `json:"conversation_id"`
		FromRunID      string         `json:"from_run_id"`
		Responsible    bool           `json:"responsible"`
		CreatedAt      time.Time      `json:"created_at"`
		Runs           []AgentRunItem `json:"runs"`
	}
	// AgentRunItem is a run the agent was asked to perform. RunID is empty
	// and Outcome "not_accepted" for one never admitted; Outcome is
	// otherwise a run outcome, a recovery disposition or "unfinished".
	AgentRunItem struct {
		RequestID      string `json:"request_id"`
		RunID          string `json:"run_id"`
		ConversationID string `json:"conversation_id"`
		Outcome        string `json:"outcome"`
		Live           bool   `json:"live"`
	}

	// AttributionView is who performed each run of a conversation.
	// HolderID is the assistant responsible for its next step, or empty.
	AttributionView struct {
		Version        int                  `json:"version"`
		ConversationID string               `json:"conversation_id"`
		HolderID       string               `json:"holder_id"`
		HolderWorkID   string               `json:"holder_work_id"`
		Runs           []RunAttributionItem `json:"runs"`
	}
	// RunAttributionItem names the project agent of one run; AssistantID
	// is empty for direct work.
	RunAttributionItem struct {
		RunID       string `json:"run_id"`
		AssistantID string `json:"assistant_id"`
		WorkID      string `json:"work_id"`
	}
)

// ProjectAgentsView contains only current membership in the workspace's project.
type ProjectAgentsView struct {
	Version int                    `json:"version"`
	Agents  []ProjectAgentIdentity `json:"agents"`
}

// ProjectAgentIdentity identifies a current project agent without work history.
type ProjectAgentIdentity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ReadProjectAgents returns the current workspace's project agents by name.
func (rt *Runtime) ReadProjectAgents(ctx context.Context) (ProjectAgentsView, error) {
	v := ProjectAgentsView{Version: ReadVersion, Agents: []ProjectAgentIdentity{}}
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) error {
		members, err := s.ActiveProjectAssistants(ctx, workspace)
		if err != nil {
			return err
		}
		for _, a := range members {
			v.Agents = append(v.Agents, ProjectAgentIdentity{ID: a.ID, Name: a.Name})
		}
		return nil
	})
	slices.SortFunc(v.Agents, func(a, b ProjectAgentIdentity) int { return strings.Compare(a.Name, b.Name) })
	return v, err
}

// OutcomeNotAccepted is the outcome of an agent run that was never
// admitted, in the read views.
const OutcomeNotAccepted = "not_accepted"

// ReadProjects is Projects as a client read view.
func (rt *Runtime) ReadProjects(ctx context.Context) (ProjectsView, error) {
	ps, err := rt.Projects(ctx)
	if err != nil {
		return ProjectsView{}, err
	}
	v := ProjectsView{Version: ReadVersion, Projects: make([]ProjectItem, len(ps))}
	for i, p := range ps {
		v.Projects[i] = projectItem(p)
	}
	return v, nil
}

// ReadProject is InspectProject as a client read view.
func (rt *Runtime) ReadProject(ctx context.Context, projectID string) (ProjectReadView, error) {
	pv, err := rt.InspectProject(ctx, projectID)
	if err != nil {
		return ProjectReadView{}, err
	}
	v := ProjectReadView{Version: ReadVersion, Project: projectItem(pv.Project), Workspaces: []WorkspaceItem{}, Agents: []AgentItem{}}
	for _, w := range pv.Workspaces {
		v.Workspaces = append(v.Workspaces, WorkspaceItem{Path: w.Workspace, AttachedAt: w.AttachedAt.UTC()})
	}
	for _, a := range pv.Agents {
		item := AgentItem{AssistantID: a.Assistant.ID, Name: a.Assistant.Name, State: "associated", AddedAt: a.AddedAt.UTC(), Work: []WorkItem{}}
		if a.Removed() {
			at := a.RemovedAt.UTC()
			item.State, item.RemovedAt = "removed", &at
		}
		for _, w := range a.Work {
			item.Work = append(item.Work, workItem(w))
		}
		v.Agents = append(v.Agents, item)
	}
	return v, nil
}

// ReadAttribution is ConversationAttribution as a client read view.
func (rt *Runtime) ReadAttribution(ctx context.Context, conversation string) (AttributionView, error) {
	a, err := rt.ConversationAttribution(ctx, conversation)
	if err != nil {
		return AttributionView{}, err
	}
	v := AttributionView{Version: ReadVersion, ConversationID: a.ConversationID, HolderID: a.HolderID, HolderWorkID: a.HolderWorkID, Runs: make([]RunAttributionItem, len(a.Runs))}
	for i, r := range a.Runs {
		v.Runs[i] = RunAttributionItem{RunID: r.RunID, AssistantID: r.AssistantID, WorkID: r.WorkID}
	}
	return v, nil
}

// AgentRunView is one agent run as a client read view item.
func AgentRunView(r AgentRun) AgentRunItem {
	outcome := r.Outcome
	if r.RunID == "" {
		outcome = OutcomeNotAccepted
	}
	return AgentRunItem{RequestID: r.RequestID, RunID: r.RunID, ConversationID: r.ConversationID, Outcome: outcome, Live: r.Live}
}

// WorkView is one piece of agent work as a client read view item.
func WorkView(w AgentWork) WorkItem { return workItem(w) }

func projectItem(p Project) ProjectItem {
	return ProjectItem{ID: p.ID, Name: p.Name, CreatedAt: p.CreatedAt.UTC()}
}

func workItem(w AgentWork) WorkItem {
	item := WorkItem{
		ID: w.ID, Kind: w.Kind, Workspace: w.Workspace, ConversationID: w.ConversationID, FromRunID: w.FromRunID,
		Responsible: w.Responsible, CreatedAt: w.CreatedAt.UTC(), Runs: make([]AgentRunItem, len(w.Runs)),
	}
	for i, r := range w.Runs {
		item.Runs[i] = AgentRunView(r)
	}
	return item
}
