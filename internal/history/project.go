package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/history/internal/sqldb"
)

// Errors about projects and project agents (spec 0036). Nothing was
// recorded when one of them is returned.
var (
	ErrProjectNotFound = errors.New("no project with that ID or name")
	ErrProjectExists   = errors.New("a project with that name already exists")
	// ErrWorkspaceTaken refuses attaching a workspace that already belongs
	// to another project.
	ErrWorkspaceTaken = errors.New("this workspace already belongs to another project")
	// ErrNoProject reports a workspace attached to no project, or not to
	// the project named.
	ErrNoProject = errors.New("this workspace is not attached to the project; attach it first")
	// ErrNotProjectAgent refuses work for an assistant that is not, or no
	// longer, an agent of the project.
	ErrNotProjectAgent = errors.New("the assistant is not an agent of this project")
	// ErrAlreadyProjectAgent refuses associating an agent twice.
	ErrAlreadyProjectAgent = errors.New("the assistant is already an agent of this project")
	// ErrConversationActive defers a takeover or an agent's turn while a
	// run of the conversation is active: one runtime owns it, and its
	// action is never duplicated. Retry once that run has ended.
	ErrConversationActive = errors.New("the conversation has an active run; wait for it to end, then take it over")
	// ErrNotResponsible refuses an agent's turn in a conversation another
	// agent, or no agent, is responsible for.
	ErrNotResponsible = errors.New("this agent is not responsible for the conversation's next step; take it over first")
	// ErrWorkReused refuses an assignment or request ID already used for
	// other work.
	ErrWorkReused = errors.New("the assignment or request ID was already used for other work")
)

// Kinds of project work.
const (
	WorkAssignment = "assignment"
	WorkTakeover   = "takeover"
)

// Project is a named body of work spanning the workspaces attached to it.
type Project struct {
	ID, Name  string
	CreatedAt time.Time
}

// ProjectWorkspace is a workspace attached to a project.
type ProjectWorkspace struct {
	Workspace  string
	AttachedAt time.Time
}

// ProjectAgent is the latest association of an assistant with a project.
// RemovedAt is zero while it is associated.
type ProjectAgent struct {
	Assistant          Assistant
	AddedAt, RemovedAt time.Time
}

// Removed reports whether the association was removed.
func (a ProjectAgent) Removed() bool { return !a.RemovedAt.IsZero() }

// AgentRun is a run a project agent was asked to perform. RunID is empty
// while no run with RequestID was accepted; otherwise Outcome is as in
// AssistantWork.
type AgentRun struct {
	RequestID, WorkID     string
	RunID, ConversationID string
	Outcome               string
	Live                  bool
	RecordedAt            time.Time
}

// AgentWork is an assignment or a takeover of a project agent. A takeover
// names its conversation and FromRunID, the conversation's latest run
// when it was taken over (empty for one without runs). Responsible
// reports whether this is still the latest work of its conversation.
type AgentWork struct {
	ID, ProjectID, AssistantID, Kind, Workspace string
	ConversationID, FromRunID                   string
	CreatedAt                                   time.Time
	Responsible                                 bool
	Runs                                        []AgentRun
}

// ProjectAgentView is a project agent with its work in the project, oldest
// first.
type ProjectAgentView struct {
	ProjectAgent
	Work []AgentWork
}

// ProjectView is everything recorded about a project.
type ProjectView struct {
	Project    Project
	Workspaces []ProjectWorkspace
	Agents     []ProjectAgentView
}

// AgentBrief is what an agent's run starts from: the project, the agent,
// its own memory (the assistant-scoped entries, without tombstones, oldest
// first), the work and the run requested. Recorded reports that the call
// returning it recorded the run, rather than finding it recorded before.
type AgentBrief struct {
	Project   Project
	Assistant Assistant
	Memory    string
	Work      AgentWork
	Run       AgentRun
	Recorded  bool
}

// RunAttribution names the project agent a run of a conversation was
// performed by. AssistantID is empty for a run the project agent did not
// perform, such as direct work.
type RunAttribution struct {
	RunID, AssistantID, WorkID string
}

// ConversationAttribution is who did each run of a conversation and who
// is responsible for its next step: HolderID is the assistant of its
// latest project work, empty when none.
type ConversationAttribution struct {
	ConversationID string
	HolderID       string
	HolderWorkID   string
	Runs           []RunAttribution
}

// CreateProject records a project called name and attaches workspace.
func (s *Store) CreateProject(ctx context.Context, workspace, name string) (Project, error) {
	if workspace == "" || name == "" {
		return Project{}, fmt.Errorf("history: incomplete project: %w", ErrInvalid)
	}
	var p Project
	err := s.writeTx(ctx, "create project", func(q *sqldb.Queries, now int64) error {
		rows, err := q.ProjectByName(ctx, name)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			return refuse(fmt.Errorf("history: %w", ErrProjectExists))
		}
		if attached, err := q.WorkspaceProject(ctx, workspace); err != nil {
			return err
		} else if len(attached) > 0 {
			return refuse(fmt.Errorf("history: %w", ErrWorkspaceTaken))
		}
		p = Project{ID: s.newID(), Name: name, CreatedAt: time.Unix(0, now)}
		if err := q.InsertProject(ctx, sqldb.InsertProjectParams{ID: p.ID, Name: name, CreatedAt: now}); err != nil {
			return err
		}
		return q.InsertProjectWorkspace(ctx, sqldb.InsertProjectWorkspaceParams{Workspace: workspace, ProjectID: p.ID, AttachedAt: now})
	})
	return p, err
}

// AttachWorkspace attaches workspace to project id. Attaching it again to
// the same project changes nothing.
func (s *Store) AttachWorkspace(ctx context.Context, workspace, id string) (ProjectWorkspace, error) {
	if workspace == "" {
		return ProjectWorkspace{}, fmt.Errorf("history: no workspace: %w", ErrInvalid)
	}
	var w ProjectWorkspace
	err := s.writeTx(ctx, "attach workspace", func(q *sqldb.Queries, now int64) error {
		if _, err := getProject(ctx, q, id); err != nil {
			return err
		}
		rows, err := q.WorkspaceProject(ctx, workspace)
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			if rows[0].ProjectID != id {
				return refuse(fmt.Errorf("history: %w", ErrWorkspaceTaken))
			}
			w = ProjectWorkspace{Workspace: workspace, AttachedAt: time.Unix(0, rows[0].AttachedAt)}
			return nil
		}
		w = ProjectWorkspace{Workspace: workspace, AttachedAt: time.Unix(0, now)}
		return q.InsertProjectWorkspace(ctx, sqldb.InsertProjectWorkspaceParams{Workspace: workspace, ProjectID: id, AttachedAt: now})
	})
	return w, err
}

// Projects lists the projects by name.
func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	rows, err := s.q.ListProjects(ctx)
	if err != nil {
		return nil, storageError("list projects", err)
	}
	out := make([]Project, len(rows))
	for i, r := range rows {
		out[i] = projectOf(r)
	}
	return out, nil
}

// ProjectByName returns the project called name.
func (s *Store) ProjectByName(ctx context.Context, name string) (Project, error) {
	rows, err := s.q.ProjectByName(ctx, name)
	if err != nil {
		return Project{}, storageError("read project", err)
	}
	if len(rows) == 0 {
		return Project{}, fmt.Errorf("history: %w", ErrProjectNotFound)
	}
	return projectOf(rows[0]), nil
}

// WorkspaceProject returns the project workspace is attached to, or
// ErrNoProject.
func (s *Store) WorkspaceProject(ctx context.Context, workspace string) (Project, error) {
	rows, err := s.q.WorkspaceProject(ctx, workspace)
	if err != nil {
		return Project{}, storageError("read project", err)
	}
	if len(rows) == 0 {
		return Project{}, fmt.Errorf("history: %w", ErrNoProject)
	}
	p, err := getProject(ctx, s.q, rows[0].ProjectID)
	if err != nil {
		// The foreign key keeps every attached project.
		return Project{}, storageError("read project", err)
	}
	return p, nil
}

// AddProjectAgent associates assistant assistantID with project id. It
// shares no memory and moves no work.
func (s *Store) AddProjectAgent(ctx context.Context, id, assistantID string) (ProjectAgent, error) {
	var a ProjectAgent
	err := s.writeTx(ctx, "add project agent", func(q *sqldb.Queries, now int64) error {
		if _, err := getProject(ctx, q, id); err != nil {
			return err
		}
		assistant, err := getActiveAssistant(ctx, q, assistantID)
		if err != nil {
			return err
		}
		active, err := q.ActiveProjectAgent(ctx, sqldb.ActiveProjectAgentParams{ProjectID: id, AssistantID: assistantID})
		if err != nil {
			return err
		}
		if len(active) > 0 {
			return refuse(fmt.Errorf("history: %w", ErrAlreadyProjectAgent))
		}
		a = ProjectAgent{Assistant: assistant, AddedAt: time.Unix(0, now)}
		return q.InsertProjectAgent(ctx, sqldb.InsertProjectAgentParams{ID: s.newID(), ProjectID: id, AssistantID: assistantID, AddedAt: now})
	})
	return a, err
}

// RemoveProjectAgent removes the association of assistantID with project
// id. The project, the agent's work and every conversation stay.
func (s *Store) RemoveProjectAgent(ctx context.Context, id, assistantID string) (ProjectAgent, error) {
	var a ProjectAgent
	err := s.writeTx(ctx, "remove project agent", func(q *sqldb.Queries, now int64) error {
		if _, err := getProject(ctx, q, id); err != nil {
			return err
		}
		active, err := activeAgent(ctx, q, id, assistantID)
		if err != nil {
			return err
		}
		if a.Assistant, err = getAssistant(ctx, q, assistantID); err != nil {
			return err
		}
		a.AddedAt, a.RemovedAt = time.Unix(0, active.AddedAt), time.Unix(0, now)
		_, err = q.RemoveProjectAgent(ctx, sqldb.RemoveProjectAgentParams{RemovedAt: nullInt(&now), ID: active.ID})
		return err
	})
	return a, err
}

// BeginAssignment records assignment workID of independent work for
// project agent assistantID in workspace, whose first run will use
// requestID, and returns its brief, in one transaction. It refuses a
// workspace outside the project and an assistant that is not its agent
// before anything is recorded. An assignment ID recorded before for the
// same agent and request records nothing new: its brief names the run
// already accepted, if any.
func (s *Store) BeginAssignment(ctx context.Context, workspace, projectID, assistantID, workID, requestID string) (AgentBrief, error) {
	if workID == "" || requestID == "" {
		return AgentBrief{}, fmt.Errorf("history: incomplete assignment: %w", ErrInvalid)
	}
	var b AgentBrief
	err := s.writeTx(ctx, "record assignment", func(q *sqldb.Queries, now int64) error {
		var err error
		if b, err = s.agentBrief(ctx, q, workspace, projectID, assistantID); err != nil {
			return err
		}
		rows, err := q.GetProjectWork(ctx, workID)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			w := sqldb.ProjectWork{ID: workID, ProjectID: projectID, AssistantID: assistantID, Kind: WorkAssignment, Workspace: workspace, CreatedAt: now}
			if err = q.InsertProjectWork(ctx, sqldb.InsertProjectWorkParams{
				ID: w.ID, ProjectID: w.ProjectID, AssistantID: w.AssistantID, Kind: w.Kind, Workspace: w.Workspace, CreatedAt: now,
			}); err != nil {
				return err
			}
			b.Work = agentWorkOf(w)
		} else {
			w := rows[0]
			if w.ProjectID != projectID || w.AssistantID != assistantID || w.Kind != WorkAssignment || w.Workspace != workspace {
				return refuse(fmt.Errorf("history: %w", ErrWorkReused))
			}
			b.Work = agentWorkOf(w)
		}
		b.Run, b.Recorded, err = recordAgentRun(ctx, q, b.Work, requestID, now)
		return err
	})
	return b, err
}

// TakeOver makes project agent assistantID responsible for the next step
// of conversation id (or a unique prefix) of workspace. It starts nothing
// and moves no earlier run: those keep their attribution. While a run of
// the conversation is active it is refused with ErrConversationActive.
// Taking over a conversation the agent is already responsible for records
// nothing new.
func (s *Store) TakeOver(ctx context.Context, workspace, projectID, assistantID, id string) (AgentWork, error) {
	conv, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return AgentWork{}, err
	}
	// Holding the conversation lock keeps a run from starting meanwhile;
	// an owner holds it for its whole run.
	lock, err := lockWait(ctx, s.root, "turns/"+conv+".lock", turnWait, ErrConflict)
	if errors.Is(err, ErrConflict) {
		return AgentWork{}, fmt.Errorf("history: %w", ErrConversationActive)
	}
	if err != nil {
		return AgentWork{}, err
	}
	defer func() { _ = lock.Close() }() // nothing to confirm on release
	var w AgentWork
	err = s.writeTx(ctx, "take over conversation", func(q *sqldb.Queries, now int64) (err error) {
		if _, err = s.agentBrief(ctx, q, workspace, projectID, assistantID); err != nil {
			return err
		}
		held, err := q.ConversationHolder(ctx, nullString(conv))
		if err != nil {
			return err
		}
		if len(held) > 0 && held[0].AssistantID == assistantID && held[0].ProjectID == projectID {
			w = agentWorkOf(held[0])
			return nil
		}
		if len(held) > 0 {
			chat, readErr := q.IsProjectChat(ctx, held[0].ID)
			if readErr != nil {
				return readErr
			}
			if chat {
				return refuse(ErrProjectChatTakeover)
			}
		}
		latest, err := q.LatestRun(ctx, conv)
		if err != nil {
			return err
		}
		row := sqldb.ProjectWork{
			ID: s.newID(), ProjectID: projectID, AssistantID: assistantID, Kind: WorkTakeover, Workspace: workspace,
			ConversationID: nullString(conv), CreatedAt: now,
		}
		if len(latest) > 0 {
			row.FromRunID = nullString(latest[0])
		}
		w = agentWorkOf(row)
		return q.InsertProjectWork(ctx, sqldb.InsertProjectWorkParams{
			ID: row.ID, ProjectID: row.ProjectID, AssistantID: row.AssistantID, Kind: row.Kind, Workspace: row.Workspace,
			ConversationID: row.ConversationID, FromRunID: row.FromRunID, CreatedAt: now,
		})
	})
	if err != nil {
		return AgentWork{}, err
	}
	w.Responsible = true
	return w, nil
}

// BeginAgentTurn records that project agent assistantID is asked to take
// the next step of conversation id (or a unique prefix) of workspace with
// a run that will use requestID, and returns its brief. It refuses a
// conversation the agent is not responsible for (ErrNotResponsible)
// before anything is recorded. A request ID recorded before for the same
// work records nothing new.
func (s *Store) BeginAgentTurn(ctx context.Context, workspace, projectID, assistantID, id, requestID string) (AgentBrief, error) {
	if requestID == "" {
		return AgentBrief{}, fmt.Errorf("history: no request ID: %w", ErrInvalid)
	}
	conv, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return AgentBrief{}, err
	}
	var b AgentBrief
	err = s.writeTx(ctx, "record agent turn", func(q *sqldb.Queries, now int64) (err error) {
		if b, err = s.agentBrief(ctx, q, workspace, projectID, assistantID); err != nil {
			return err
		}
		held, err := q.ConversationHolder(ctx, nullString(conv))
		if err != nil {
			return err
		}
		if len(held) == 0 || held[0].AssistantID != assistantID || held[0].ProjectID != projectID {
			return refuse(fmt.Errorf("history: %w", ErrNotResponsible))
		}
		b.Work = agentWorkOf(held[0])
		b.Work.Responsible = true
		b.Run, b.Recorded, err = recordAgentRun(ctx, q, b.Work, requestID, now)
		return err
	})
	return b, err
}

func checkProjectAdmission(ctx context.Context, q *sqldb.Queries, target string, o Options) error {
	if err := checkProjectAssignment(ctx, q, o.ProjectAssignmentWorkID); err != nil {
		return err
	}
	return checkProjectTurnHolder(ctx, q, target, o.ProjectTurnWorkID)
}

// checkProjectAssignment rechecks authorization for the first turn of an
// assignment. Unlike turns and chats, it does not yet hold a conversation.
func checkProjectAssignment(ctx context.Context, q *sqldb.Queries, workID string) error {
	if workID == "" {
		return nil
	}
	rows, err := q.GetProjectWork(ctx, workID)
	if err != nil {
		return err
	}
	if len(rows) != 1 || rows[0].Kind != WorkAssignment {
		return refuse(ErrNotResponsible)
	}
	_, err = activeAgent(ctx, q, rows[0].ProjectID, rows[0].AssistantID)
	return err
}

// checkProjectTurnHolder runs under the acceptance transaction and the
// conversation lock. A takeover between preparing and admitting a turn
// must not let the previous agent start.
func checkProjectTurnHolder(ctx context.Context, q *sqldb.Queries, conversation, workID string) error {
	if workID == "" {
		return nil
	}
	held, err := q.ConversationHolder(ctx, nullString(conversation))
	if err != nil {
		return err
	}
	if len(held) == 0 || held[0].ID != workID {
		return refuse(ErrNotResponsible)
	}
	_, err = activeAgent(ctx, q, held[0].ProjectID, held[0].AssistantID)
	return err
}

// ForgetAgentRun removes the requested run requestID while no run was
// accepted for it, so that an agent turn refused before acceptance leaves
// no trace. A requested run with an accepted run is kept.
func (s *Store) ForgetAgentRun(ctx context.Context, requestID string) error {
	return s.writeTx(ctx, "forget agent run", func(q *sqldb.Queries, _ int64) error {
		runs, err := q.WorkRunRequest(ctx, sql.NullString{String: requestID, Valid: true})
		if err != nil || len(runs) > 0 {
			return err
		}
		return q.DeleteUnlinkedProjectAgentRun(ctx, requestID)
	})
}

// recordAgentRun inserts the requested run of work and reports true, or
// returns the one recorded before, linked to the run of its request ID if
// one was accepted.
func recordAgentRun(ctx context.Context, q *sqldb.Queries, w AgentWork, requestID string, now int64) (AgentRun, bool, error) {
	rows, err := q.GetProjectAgentRun(ctx, requestID)
	if err != nil {
		return AgentRun{}, false, err
	}
	runs, err := q.WorkRunRequest(ctx, sql.NullString{String: requestID, Valid: true})
	if err != nil {
		return AgentRun{}, false, err
	}
	if len(rows) == 0 {
		if len(runs) > 0 {
			return AgentRun{}, false, refuse(fmt.Errorf("history: %w", ErrWorkReused))
		}
		r := sqldb.ProjectAgentRun{RequestID: requestID, WorkID: w.ID, RecordedAt: now}
		return agentRunOf(r), true, q.InsertProjectAgentRun(ctx, sqldb.InsertProjectAgentRunParams{RequestID: requestID, WorkID: w.ID, RecordedAt: now})
	}
	r := rows[0]
	if r.WorkID != w.ID {
		return AgentRun{}, false, refuse(fmt.Errorf("history: %w", ErrWorkReused))
	}
	if !r.RunID.Valid && len(runs) > 0 {
		// Accepted, but its process ended before linking it.
		if err := linkAgentRun(ctx, q, requestID, runs[0]); err != nil {
			return AgentRun{}, false, err
		}
		r.RunID = nullString(runs[0])
	}
	return agentRunOf(r), false, nil
}

// LinkAgentRun links the requested run requestID to its accepted run and
// an assignment to the conversation that run started. Each keeps its
// first link.
func (s *Store) LinkAgentRun(ctx context.Context, requestID, runID string) error {
	if requestID == "" || runID == "" {
		return fmt.Errorf("history: incomplete link: %w", ErrInvalid)
	}
	return s.writeTx(ctx, "link agent run", func(q *sqldb.Queries, _ int64) error {
		return linkAgentRun(ctx, q, requestID, runID)
	})
}

func linkAgentRun(ctx context.Context, q *sqldb.Queries, requestID, runID string) error {
	rows, err := q.GetProjectAgentRun(ctx, requestID)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return refuse(fmt.Errorf("history: no agent run with that request ID: %w", ErrInvalid))
	}
	out, err := q.RunOutcome(ctx, runID)
	if err != nil {
		return err
	}
	if len(out) == 0 {
		return refuse(fmt.Errorf("history: %w", ErrRunNotFound))
	}
	if err := q.LinkProjectAgentRun(ctx, sqldb.LinkProjectAgentRunParams{RunID: nullString(runID), RequestID: requestID}); err != nil {
		return err
	}
	return q.LinkProjectWork(ctx, sqldb.LinkProjectWorkParams{ConversationID: nullString(out[0].ConversationID), ID: rows[0].WorkID})
}

// AcceptedAgentTurn finds the original turn independently of the current
// holder. A receipt belongs to one workspace, project, agent and conversation.
func (s *Store) AcceptedAgentTurn(ctx context.Context, workspace, projectID, assistantID, conversation, requestID string) (AgentRun, error) {
	rows, err := s.q.GetProjectAgentRun(ctx, requestID)
	if err != nil {
		return AgentRun{}, storageError("read agent turn receipt", err)
	}
	if len(rows) == 0 {
		return AgentRun{}, nil
	}
	work, err := s.q.GetProjectWork(ctx, rows[0].WorkID)
	if err != nil || len(work) == 0 {
		return AgentRun{}, storageError("read agent turn work", errors.Join(err, errors.New("recorded work missing")))
	}
	w := agentWorkOf(work[0])
	if w.Workspace != workspace || w.ProjectID != projectID || w.AssistantID != assistantID || w.ConversationID != conversation {
		return AgentRun{}, ErrWorkReused
	}
	return s.agentRunOutcome(ctx, rows[0])
}

// AgentRun returns the requested run requestID with its outcome.
func (s *Store) AgentRun(ctx context.Context, requestID string) (AgentRun, error) {
	rows, err := s.q.GetProjectAgentRun(ctx, requestID)
	if err != nil {
		return AgentRun{}, storageError("read agent run", err)
	}
	if len(rows) == 0 {
		return AgentRun{}, fmt.Errorf("history: no agent run with that request ID: %w", ErrInvalid)
	}
	return s.agentRunOutcome(ctx, rows[0])
}

// ActiveProjectAssistants lists current members of the workspace's project,
// without reading their work history or memory. An unattached workspace
// has no project assistants.
func (s *Store) ActiveProjectAssistants(ctx context.Context, workspace string) ([]Assistant, error) {
	p, err := s.WorkspaceProject(ctx, workspace)
	if errors.Is(err, ErrNoProject) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ProjectAgents(ctx, p.ID)
	if err != nil {
		return nil, storageError("read project agents", err)
	}
	out := make([]Assistant, 0, len(rows))
	for _, row := range rows {
		if !row.RemovedAt.Valid {
			out = append(out, Assistant{ID: row.AssistantID, Name: row.Name})
		}
	}
	return out, nil
}

// ViewProject returns everything recorded about project id: its
// workspaces, each agent ever associated (by latest association) with its
// work and that work's runs and outcomes as the history records them. It
// records nothing.
func (s *Store) ViewProject(ctx context.Context, id string) (ProjectView, error) {
	p, err := getProject(ctx, s.q, id)
	if r, ok := errors.AsType[*refusal](err); ok {
		return ProjectView{}, r.err
	}
	if err != nil {
		return ProjectView{}, storageError("read project", err)
	}
	v := ProjectView{Project: p}
	wss, err := s.q.ProjectWorkspaces(ctx, id)
	if err != nil {
		return ProjectView{}, storageError("read project", err)
	}
	for _, w := range wss {
		v.Workspaces = append(v.Workspaces, ProjectWorkspace{Workspace: w.Workspace, AttachedAt: time.Unix(0, w.AttachedAt)})
	}
	agents, err := s.q.ProjectAgents(ctx, id)
	if err != nil {
		return ProjectView{}, storageError("read project agents", err)
	}
	index := map[string]int{}
	for _, r := range agents {
		a := ProjectAgent{
			Assistant: Assistant{ID: r.AssistantID, Name: r.Name, CreatedAt: time.Unix(0, r.AssistantCreatedAt)},
			AddedAt:   time.Unix(0, r.AddedAt), RemovedAt: timeOf(r.RemovedAt),
		}
		if i, ok := index[r.AssistantID]; ok {
			v.Agents[i].ProjectAgent = a // a later association
			continue
		}
		index[r.AssistantID] = len(v.Agents)
		v.Agents = append(v.Agents, ProjectAgentView{ProjectAgent: a})
	}
	work, err := s.q.ProjectWorkList(ctx, id)
	if err != nil {
		return ProjectView{}, storageError("read project work", err)
	}
	for _, row := range work {
		w, err := s.agentWork(ctx, row)
		if err != nil {
			return ProjectView{}, err
		}
		if i, ok := index[w.AssistantID]; ok {
			v.Agents[i].Work = append(v.Agents[i].Work, w)
		}
	}
	return v, nil
}

// Attribution returns who performed each run of conversation id (or a
// unique prefix) of workspace and who is responsible for its next step.
func (s *Store) Attribution(ctx context.Context, workspace, id string) (ConversationAttribution, error) {
	conv, err := s.resolve(ctx, workspace, id)
	if err != nil {
		return ConversationAttribution{}, err
	}
	a := ConversationAttribution{ConversationID: conv}
	held, err := s.q.ConversationHolder(ctx, nullString(conv))
	if err != nil {
		return a, storageError("read attribution", err)
	}
	if len(held) > 0 {
		a.HolderID, a.HolderWorkID = held[0].AssistantID, held[0].ID
	}
	runs, err := s.q.ConversationRunRequests(ctx, conv)
	if err != nil {
		return a, storageError("read attribution", err)
	}
	for _, r := range runs {
		ra := RunAttribution{RunID: r.ID}
		if r.ClientRequestID.Valid {
			rows, err := s.q.GetProjectAgentRun(ctx, r.ClientRequestID.String)
			if err != nil {
				return a, storageError("read attribution", err)
			}
			if len(rows) > 0 {
				work, err := s.q.GetProjectWork(ctx, rows[0].WorkID)
				if err != nil || len(work) == 0 {
					return a, storageError("read attribution", errors.Join(err, errors.New("agent run without work")))
				}
				ra.AssistantID, ra.WorkID = work[0].AssistantID, work[0].ID
			}
		}
		a.Runs = append(a.Runs, ra)
	}
	return a, nil
}

// agentWork adds the runs of a work row, their outcomes and whether the
// work is still responsible for its conversation.
func (s *Store) agentWork(ctx context.Context, row sqldb.ProjectWork) (AgentWork, error) {
	w := agentWorkOf(row)
	if w.ConversationID != "" {
		held, err := s.q.ConversationHolder(ctx, row.ConversationID)
		if err != nil {
			return w, storageError("read project work", err)
		}
		w.Responsible = len(held) > 0 && held[0].ID == w.ID
	}
	runs, err := s.q.ProjectAgentRuns(ctx, w.ID)
	if err != nil {
		return w, storageError("read project work", err)
	}
	for _, r := range runs {
		ar, err := s.agentRunOutcome(ctx, r)
		if err != nil {
			return w, err
		}
		w.Runs = append(w.Runs, ar)
		if w.ConversationID == "" && ar.ConversationID != "" {
			// Accepted, but its process ended before linking it.
			w.ConversationID = ar.ConversationID
			held, err := s.q.ConversationHolder(ctx, nullString(w.ConversationID))
			if err != nil {
				return w, storageError("read project work", err)
			}
			w.Responsible = len(held) == 0 || held[0].ID == w.ID
		}
	}
	return w, nil
}

// agentRunOutcome adds the run of a requested run and its outcome. One
// whose link was never saved finds its run by request ID.
func (s *Store) agentRunOutcome(ctx context.Context, row sqldb.ProjectAgentRun) (AgentRun, error) {
	r := agentRunOf(row)
	if r.RunID == "" {
		runs, err := s.q.WorkRunRequest(ctx, sql.NullString{String: r.RequestID, Valid: true})
		if err != nil {
			return r, storageError("read agent run", err)
		}
		if len(runs) == 0 {
			return r, nil // never accepted
		}
		r.RunID = runs[0]
	}
	out, err := s.q.RunOutcome(ctx, r.RunID)
	if err != nil || len(out) == 0 {
		return r, storageError("read agent run", errors.Join(err, errors.New("linked run missing")))
	}
	r.ConversationID = out[0].ConversationID
	r.Outcome = turnOutcome(out[0].Outcome, out[0].Disposition)
	if r.Outcome == OutcomeUnfinished {
		if r.Live, err = s.live(r.ConversationID); err != nil {
			return r, err
		}
	}
	return r, nil
}

// agentBrief checks that workspace is attached to project id and that
// assistantID is its agent, and returns the agent's own memory.
func (s *Store) agentBrief(ctx context.Context, q *sqldb.Queries, workspace, id, assistantID string) (AgentBrief, error) {
	var b AgentBrief
	var err error
	if b.Project, err = getProject(ctx, q, id); err != nil {
		return b, err
	}
	attached, err := q.WorkspaceProject(ctx, workspace)
	if err != nil {
		return b, err
	}
	if len(attached) == 0 || attached[0].ProjectID != id {
		return b, refuse(fmt.Errorf("history: %w", ErrNoProject))
	}
	if b.Assistant, err = getAssistant(ctx, q, assistantID); err != nil {
		return b, err
	}
	if _, err = activeAgent(ctx, q, id, assistantID); err != nil {
		return b, err
	}
	if b.Memory, err = s.readMemory(b.Assistant); err != nil {
		return b, refuse(err)
	}
	return b, nil
}

func activeAgent(ctx context.Context, q *sqldb.Queries, id, assistantID string) (sqldb.ProjectAgent, error) {
	active, err := q.ActiveProjectAgent(ctx, sqldb.ActiveProjectAgentParams{ProjectID: id, AssistantID: assistantID})
	if err != nil {
		return sqldb.ProjectAgent{}, err
	}
	if len(active) == 0 {
		return sqldb.ProjectAgent{}, refuse(fmt.Errorf("history: %w", ErrNotProjectAgent))
	}
	return active[0], nil
}

// getProject reads project id; a missing one is a refusal.
func getProject(ctx context.Context, q *sqldb.Queries, id string) (Project, error) {
	rows, err := q.GetProject(ctx, id)
	if err != nil {
		return Project{}, err
	}
	if len(rows) == 0 {
		return Project{}, refuse(fmt.Errorf("history: %w", ErrProjectNotFound))
	}
	return projectOf(rows[0]), nil
}

func projectOf(r sqldb.Project) Project {
	return Project{ID: r.ID, Name: r.Name, CreatedAt: time.Unix(0, r.CreatedAt)}
}

func agentWorkOf(r sqldb.ProjectWork) AgentWork {
	return AgentWork{
		ID: r.ID, ProjectID: r.ProjectID, AssistantID: r.AssistantID, Kind: r.Kind, Workspace: r.Workspace,
		ConversationID: r.ConversationID.String, FromRunID: r.FromRunID.String, CreatedAt: time.Unix(0, r.CreatedAt),
	}
}

func agentRunOf(r sqldb.ProjectAgentRun) AgentRun {
	return AgentRun{RequestID: r.RequestID, WorkID: r.WorkID, RunID: r.RunID.String, RecordedAt: time.Unix(0, r.RecordedAt)}
}

// LockAssignmentPlacement serializes detached checkout provisioning for a
// request across local owners. The caller releases it at run admission.
func (s *Store) LockAssignmentPlacement(ctx context.Context, key string) (func(), error) {
	lock, err := lockWait(ctx, s.root, "turns/placement-"+key+".lock", turnWait, ErrConflict)
	if err != nil {
		return nil, err
	}
	return func() { _ = lock.Close() }, nil
}
