package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// Project agency (spec 0036). A project is an explicit identity that spans
// the workspaces (checkouts) attached to it. An assistant may be associated
// with it as a project agent: a project has none, one or several, and
// direct work never needs one. A project agent works through ordinary
// agent runs of Run (ADR 0011). It is given independent work by
// AssignWork, and becomes responsible for the next step of a saved
// conversation by TakeOver; earlier runs keep their attribution. Nothing
// here coordinates agents, shares memory between them or moves active
// work: a conversation with an active run is not taken over.
type (
	// Project is a named body of work spanning attached workspaces.
	Project = history.Project
	// ProjectWorkspace is a workspace attached to a project.
	ProjectWorkspace = history.ProjectWorkspace
	// ProjectAgent is the latest association of an assistant with a project.
	ProjectAgent = history.ProjectAgent
	// AgentWork is an assignment or takeover of a project agent.
	AgentWork = history.AgentWork
	// AgentRun is a run a project agent was asked to perform, with its
	// outcome as the history records it.
	AgentRun = history.AgentRun
	// ProjectView is everything recorded about a project.
	ProjectView = history.ProjectView
	// ProjectAgentView is a project agent with its work.
	ProjectAgentView = history.ProjectAgentView
	// ConversationAttribution is who performed each run of a conversation
	// and which agent, if any, is responsible for its next step.
	ConversationAttribution = history.ConversationAttribution
	// RunAttribution names the project agent of one run, or none.
	RunAttribution = history.RunAttribution
)

// Kinds of project work.
const (
	WorkAssignment = history.WorkAssignment
	WorkTakeover   = history.WorkTakeover
)

// Errors about projects. Nothing was recorded or sent when one of them is
// returned.
var (
	ErrProjectNotFound = history.ErrProjectNotFound
	ErrProjectExists   = history.ErrProjectExists
	// ErrWorkspaceTaken refuses attaching a workspace of another project.
	ErrWorkspaceTaken = history.ErrWorkspaceTaken
	// ErrNoProject: the workspace of the Runtime is not attached to the
	// project (or to any, for ProjectHere).
	ErrNoProject           = history.ErrNoProject
	ErrNotProjectAgent     = history.ErrNotProjectAgent
	ErrAlreadyProjectAgent = history.ErrAlreadyProjectAgent
	// ErrConversationActive defers a takeover or an agent's turn while a
	// run of the conversation is active; retry once it has ended.
	ErrConversationActive = history.ErrConversationActive
	// ErrNotResponsible refuses an agent's turn in a conversation it is
	// not responsible for.
	ErrNotResponsible = history.ErrNotResponsible
	// ErrWorkReused refuses an assignment or request ID used for other work.
	ErrWorkReused = history.ErrWorkReused
)

// Request ID prefixes of the runs project agents are asked to perform,
// followed by the client's ID.
const (
	AssignmentRequestPrefix = "project-assignment:"
	AgentTurnRequestPrefix  = "project-turn:"
	// MaxProjectName is the longest project name, in bytes.
	MaxProjectName = 64
	// MaxInstruction is the longest instruction to an agent, in bytes.
	MaxInstruction = 16384
	// MaxAgentRunID is the longest ID of AgentRunOptions.
	MaxAgentRunID = MaxRequestID - len(AssignmentRequestPrefix)
)

// AgentRunOptions are the choices of one run of a project agent.
type AgentRunOptions struct {
	// ID names the assignment (AssignWork) or the request (AgentTurn) so
	// that sending it again starts nothing new (default: random), at most
	// MaxAgentRunID bytes.
	ID string
	// Model chooses the model of the run, as Request.Model does.
	Model inference.Config
	// Placement applies only to a new assignment.
	Placement SessionPlacement
	// Name is the optional display title of a new assignment.
	Name string
	// Machine selects local, a saved role, or an exact paired Computer/workspace.
	Machine            string
	beforeAssignment   func(context.Context, string) error
	codingConversation bool
	placedSession      bool
	// ExpectedRunID optionally pins an AgentTurn to the conversation revision.
	ExpectedRunID string
	// Skill optionally names one skill for AssistantChat or ProjectAgentChat.
	Skill string
	// Attachments are files for AssistantChat or ProjectAgentChat, as in
	// Request.Attachments.
	Attachments []string
	// Questions enables interactive local user questions for chat and its work.
	Questions      bool
	questionOrigin string
	// Observe, which may be nil, receives the events of the run.
	Observe func(Event)
}

func (opt AgentRunOptions) chatSkills() []string {
	if opt.Skill == "" {
		return nil
	}
	return []string{opt.Skill}
}

// CreateProject records a project called name, which must be unique, and
// attaches the workspace of rt to it. It creates no agent.
func (rt *Runtime) CreateProject(ctx context.Context, name string) (Project, error) {
	if !validName(name) || len(name) > MaxProjectName {
		return Project{}, &inference.InputError{Field: "name", Message: fmt.Sprintf("a project name is 1 to %d printable bytes without surrounding space", MaxProjectName)}
	}
	var p Project
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		p, err = s.CreateProject(ctx, workspace, name)
		return err
	})
	return p, err
}

// AttachToProject attaches the workspace of rt, another checkout, to
// project projectID. A workspace belongs to at most one project.
func (rt *Runtime) AttachToProject(ctx context.Context, projectID string) (ProjectWorkspace, error) {
	var w ProjectWorkspace
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		w, err = s.AttachWorkspace(ctx, workspace, projectID)
		return err
	})
	return w, err
}

// Projects lists the projects of the data directory by name.
func (rt *Runtime) Projects(ctx context.Context) ([]Project, error) {
	var out []Project
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		out, err = s.Projects(ctx)
		return err
	})
	return out, err
}

// ProjectByName returns the project called name.
func (rt *Runtime) ProjectByName(ctx context.Context, name string) (Project, error) {
	var p Project
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		p, err = s.ProjectByName(ctx, name)
		return err
	})
	return p, err
}

// ProjectHere returns the project the workspace of rt is attached to, or
// ErrNoProject.
func (rt *Runtime) ProjectHere(ctx context.Context) (Project, error) {
	var p Project
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		p, err = s.WorkspaceProject(ctx, workspace)
		return err
	})
	return p, err
}

// AddProjectAgent associates assistant assistantID with project projectID.
// The assistant keeps its memory to itself; no work moves.
func (rt *Runtime) AddProjectAgent(ctx context.Context, projectID, assistantID string) (ProjectAgent, error) {
	var a ProjectAgent
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.AddProjectAgent(ctx, projectID, assistantID)
		return err
	})
	return a, err
}

// RemoveProjectAgent removes the association. The agent can no longer be
// given work in the project; the project, its work and every conversation
// stay accessible, also to direct work.
func (rt *Runtime) RemoveProjectAgent(ctx context.Context, projectID, assistantID string) (ProjectAgent, error) {
	var a ProjectAgent
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.RemoveProjectAgent(ctx, projectID, assistantID)
		return err
	})
	return a, err
}

// InspectProject returns the project's workspaces and agents, each agent's
// work with its runs and their outcomes as the shared history records
// them. It records nothing and starts nothing.
func (rt *Runtime) InspectProject(ctx context.Context, projectID string) (ProjectView, error) {
	var v ProjectView
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		v, err = s.ViewProject(ctx, projectID)
		return err
	})
	return v, err
}

// ConversationAttribution returns which project agent, if any, performed
// each run of conversation (or a unique prefix) of the workspace of rt,
// and which is responsible for its next step.
func (rt *Runtime) ConversationAttribution(ctx context.Context, conversation string) (ConversationAttribution, error) {
	var a ConversationAttribution
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		a, err = s.Attribution(ctx, workspace, conversation)
		return err
	})
	return a, err
}

// TakeOver makes project agent assistantID responsible for the next step
// of a saved conversation of the workspace of rt, which must be attached
// to the project. It starts nothing; earlier runs keep their attribution
// and direct work in the conversation stays possible. While a run of the
// conversation is active it is ErrConversationActive. Taking over a
// conversation the agent is already responsible for records nothing new.
func (rt *Runtime) TakeOver(ctx context.Context, projectID, assistantID, conversation string) (AgentWork, error) {
	var w AgentWork
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		w, err = s.TakeOver(ctx, workspace, projectID, assistantID, conversation)
		return err
	})
	return w, err
}

// AssignWork gives project agent assistantID independent work: one agent
// run through Run in a new conversation of the workspace of rt, which must
// be attached to the project. ctx must have a deadline, as for Run. Its
// prompt names the project and the agent and quotes the agent's own
// memory (never another agent's or a responsibility's) and instruction.
// The run's request ID is AssignmentRequestPrefix and the assignment ID.
// Resending an assignment ID whose run was accepted starts nothing and is
// a *RefusalError of reason RefusedDuplicate naming that run.
func (rt *Runtime) AssignWork(ctx context.Context, projectID, assistantID, instruction string, opt AgentRunOptions) (AgentRun, inference.Result, error) {
	if opt.Name != "" && !validName(opt.Name) {
		return AgentRun{}, inference.Result{}, &inference.InputError{Field: "name", Message: "use a printable session name without surrounding space"}
	}
	if opt.Skill != "" {
		return AgentRun{}, inference.Result{}, &inference.InputError{Field: "skills", Message: "explicit skill selection is not supported on an assignment"}
	}
	if len(opt.Attachments) > 0 {
		return AgentRun{}, inference.Result{}, &inference.InputError{Field: "attachments", Message: "attachments are not supported on an assignment"}
	}
	id, err := agentRunID(opt.ID, instruction)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	if err := validatePlacement(opt.Placement); err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	if opt.Name != "" || opt.Machine != "" || opt.Placement.Worktree || opt.beforeAssignment != nil || opt.questionOrigin != "" {
		opt.codingConversation = true
	}
	if opt.Placement.Worktree {
		return rt.assignPlaced(ctx, projectID, assistantID, instruction, id, opt)
	}
	// Refuse before creating a coordination link for an unavailable target.
	if opt.Machine != "" {
		if _, _, err := rt.selectSessionMachine(ctx, opt.Machine); err != nil {
			return AgentRun{}, inference.Result{}, err
		}
	}
	requestID := AssignmentRequestPrefix + id
	if opt.beforeAssignment != nil {
		checkout, err := rt.canonicalWorkspace()
		if err != nil {
			return AgentRun{}, inference.Result{}, err
		}
		if err := opt.beforeAssignment(ctx, checkout); err != nil {
			return AgentRun{}, inference.Result{}, err
		}
	}
	return rt.agentRun(ctx, opt, false, func(s *history.Store, workspace string) (history.AgentBrief, Request, error) {
		b, err := s.BeginAssignment(ctx, workspace, projectID, assistantID, id, requestID)
		req := Request{Prompt: assignmentPrompt(b, instruction, ""), Model: opt.Model, RequestID: requestID,
			projectAssignmentWorkID: b.Work.ID, questionRoute: questionRoute{opt.Questions, opt.questionOrigin, b.Assistant.Name, b.Project.Name}}
		if opt.codingConversation {
			var guidance strings.Builder
			agentIntro(&guidance, b)
			req.Prompt, req.assignmentGuidance = instruction, guidance.String()
			req.Name, req.Machine, req.placedSession = opt.Name, opt.Machine, opt.placedSession
			req.launchChoice = "assistant conversation"
		}
		return b, req, err
	})
}

// AgentTurn asks project agent assistantID to take the next step of a
// conversation it is responsible for (see TakeOver; an assignment's
// conversation is its agent's): one agent run that continues it through
// Run. ctx must have a deadline. It refuses a conversation another agent,
// or none, is responsible for (ErrNotResponsible) and one with an active
// run (ErrConversationActive): never a follow-up, never a second run.
// A turn refused before its run was accepted, such as by a run that
// started meanwhile, leaves no record. The run's request ID is
// AgentTurnRequestPrefix and opt.ID; resending it starts nothing new.
func (rt *Runtime) AgentTurn(ctx context.Context, projectID, assistantID, conversation, message string, opt AgentRunOptions) (AgentRun, inference.Result, error) {
	if opt.Skill != "" {
		return AgentRun{}, inference.Result{}, &inference.InputError{Field: "skills", Message: "explicit skill selection is not supported on a project agent turn"}
	}
	if len(opt.Attachments) > 0 {
		return AgentRun{}, inference.Result{}, &inference.InputError{Field: "attachments", Message: "attachments are not supported on a project agent turn"}
	}
	id, err := agentRunID(opt.ID, message)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	requestID := AgentTurnRequestPrefix + id
	return rt.agentRun(ctx, opt, true, func(s *history.Store, workspace string) (history.AgentBrief, Request, error) {
		// An exact target can recover an accepted run even if a different
		// agent is now responsible or another turn is busy. Legacy CLI
		// calls may use prefixes; BeginAgentTurn resolves those below.
		if len(conversation) == 32 {
			prior, readErr := s.AcceptedAgentTurn(ctx, workspace, projectID, assistantID, conversation, requestID)
			if readErr != nil {
				return history.AgentBrief{}, Request{}, readErr
			}
			if prior.RunID != "" {
				return history.AgentBrief{Run: prior}, Request{}, nil
			}
		}
		if live, err := s.LiveRun(ctx, workspace, conversation); err != nil || live != "" {
			if err == nil {
				err = conversationActive(conversation, live)
			}
			return history.AgentBrief{}, Request{}, err
		}
		b, err := s.BeginAgentTurn(ctx, workspace, projectID, assistantID, conversation, requestID)
		req := Request{Prompt: agentTurnPrompt(b, message), Model: opt.Model, RequestID: requestID,
			Conversation: b.Work.ConversationID, NextTurn: true, ExpectedRunID: opt.ExpectedRunID, projectTurnWorkID: b.Work.ID}
		return b, req, err
	})
}

func conversationActive(conversation, live string) error {
	return fmt.Errorf("conversation %s is working in run %s: %w", conversation, live, ErrConversationActive)
}

// agentRun records a project agent's run with begin, then starts it
// through Run and links it once accepted, as Trigger does. With
// forgetRefused, a run this call recorded that Run did not accept is
// removed again.
func (rt *Runtime) agentRun(ctx context.Context, opt AgentRunOptions, forgetRefused bool, begin func(*history.Store, string) (history.AgentBrief, Request, error)) (AgentRun, inference.Result, error) {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	defer func() { _ = store.Close() }()
	brief, req, err := begin(store, workspace)
	if err != nil {
		return AgentRun{}, inference.Result{}, err
	}
	requestID := brief.Run.RequestID
	if brief.Run.RunID != "" {
		r, rerr := store.AgentRun(ctx, requestID)
		if rerr != nil {
			return AgentRun{}, inference.Result{}, rerr
		}
		dup := &history.DuplicateError{RunID: r.RunID, ConversationID: r.ConversationID, Outcome: r.Outcome}
		return r, inference.Result{}, &RefusalError{Reason: RefusedDuplicate, RunID: r.RunID, ConversationID: r.ConversationID, Outcome: r.Outcome, Err: dup}
	}
	rt.hit("after-agent-record")
	run := brief.Run
	var linkErr error
	link := func(runID string) {
		bounded, cancel := rt.bounded(ctx)
		defer cancel()
		linkErr = store.LinkAgentRun(bounded, requestID, runID)
	}
	observe := func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" && run.RunID == "" {
			run.RunID, run.ConversationID = e.Accepted.RunID, e.Accepted.ConversationID
			link(run.RunID)
		}
		if opt.Observe != nil {
			opt.Observe(e)
		}
	}
	result, err := rt.Run(ctx, req, observe)
	if refused, ok := errors.AsType[*RefusalError](err); ok && refused.Reason == RefusedDuplicate && run.RunID == "" {
		// Accepted by another call meanwhile.
		run.RunID, run.ConversationID = refused.RunID, refused.ConversationID
		link(run.RunID)
	}
	if refused, ok := errors.AsType[*RefusalError](err); ok && refused.Reason == RefusedConversationLive {
		// A run of the conversation started after begin checked it.
		err = conversationActive(refused.Conversation, refused.RunID)
	}
	if err != nil && run.RunID == "" && forgetRefused && brief.Recorded {
		forget, cancel := rt.bounded(ctx)
		defer cancel()
		if ferr := store.ForgetAgentRun(forget, requestID); ferr != nil {
			err = errors.Join(err, fmt.Errorf("the refused agent run stays recorded as not accepted: %w", ferr))
		}
	}
	if run.RunID != "" {
		read, cancel := rt.bounded(ctx)
		defer cancel()
		if r, rerr := store.AgentRun(read, requestID); rerr == nil {
			run = r
		}
	}
	if linkErr != nil {
		linkErr = fmt.Errorf("the agent's link to run %s was not saved; status still finds it by request ID: %w", run.RunID, linkErr)
	}
	return run, result, errors.Join(err, linkErr)
}

// agentRunID validates the client's ID (or draws one) and the text.
func agentRunID(id, text string) (string, error) {
	if !validText(text, MaxInstruction) {
		return "", &inference.InputError{Field: "instruction", Message: fmt.Sprintf("an instruction is 1 to %d bytes of text", MaxInstruction)}
	}
	if id == "" {
		id = rand.Text()
	}
	if !ValidRequestID(id) || len(id) > MaxAgentRunID {
		return "", &inference.InputError{Field: "id", Message: "the assignment or request ID is invalid"}
	}
	return id, nil
}

// agentIntro names the agent and the project and quotes the agent's
// memory.
func agentIntro(p *strings.Builder, b history.AgentBrief) {
	fmt.Fprintf(p, "You are %q (assistant ID %s), a project agent of project %q (project ID %s).\n\n",
		b.Assistant.Name, b.Assistant.ID, b.Project.Name, b.Project.ID)
	p.WriteString(history.MemoryContext(b.Memory))
}

const assignmentPromptEnd = "\n\nDo it, then report what you did and what remains."

func assignmentPromptHeader(workID string) string {
	return "The user assigned you this work (assignment " + workID + ") in this workspace:\n"
}

// assignmentPrompt is the prompt of an assignment's run.
func assignmentPrompt(b history.AgentBrief, instruction, name string) string {
	var p strings.Builder
	agentIntro(&p, b)
	if name != "" {
		fmt.Fprintf(&p, "Session name: %s\n", name)
	}
	p.WriteString(assignmentPromptHeader(b.Work.ID))
	p.WriteString(instruction)
	p.WriteString(assignmentPromptEnd)
	return p.String()
}

// assignmentInstruction recovers a title source without quoting the
// generated introduction or memory. Take the last header: any copies
// inside memory necessarily precede the one the runtime appended.
func assignmentInstruction(prompt, workID string) string {
	body, ok := strings.CutSuffix(prompt, assignmentPromptEnd)
	if !ok {
		return ""
	}
	header := assignmentPromptHeader(workID)
	if i := strings.LastIndex(body, header); i >= 0 {
		return body[i+len(header):]
	}
	return ""
}

// agentTurnPrompt is the prompt of an agent's turn in a conversation it is
// responsible for. Earlier turns may be the user's direct work or another
// agent's.
func agentTurnPrompt(b history.AgentBrief, message string) string {
	var p strings.Builder
	agentIntro(&p, b)
	fmt.Fprintf(&p, "You are now responsible for the next step of this conversation (work %s). Earlier turns may have been done directly by the user or by another agent; they remain theirs.\n\nThe user's message:\n%s", b.Work.ID, message)
	return p.String()
}

// assignmentTitle uses a generated title, when present, without changing the saved task.
func assignmentTitle(prompt, workID string) string {
	body, _ := strings.CutSuffix(prompt, assignmentPromptEnd)
	if i := strings.LastIndex(body, assignmentPromptHeader(workID)); i >= 0 {
		before := strings.TrimSuffix(body[:i], "\n")
		if j := strings.LastIndexByte(before, '\n'); j >= 0 {
			if name, ok := strings.CutPrefix(before[j+1:], "Session name: "); ok && validName(name) {
				return name
			}
		}
	}
	return assignmentInstruction(prompt, workID)
}
