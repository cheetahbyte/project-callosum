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

type (
	Project                 = history.Project
	ProjectWorkspace        = history.ProjectWorkspace
	ProjectAgent            = history.ProjectAgent
	AgentWork               = history.AgentWork
	AgentRun                = history.AgentRun
	ProjectView             = history.ProjectView
	ProjectAgentView        = history.ProjectAgentView
	ConversationAttribution = history.ConversationAttribution
	RunAttribution          = history.RunAttribution
)

const (
	WorkAssignment = history.WorkAssignment
	WorkTakeover   = history.WorkTakeover
)

var (
	ErrProjectNotFound     = history.ErrProjectNotFound
	ErrProjectExists       = history.ErrProjectExists
	ErrWorkspaceTaken      = history.ErrWorkspaceTaken
	ErrNoProject           = history.ErrNoProject
	ErrNotProjectAgent     = history.ErrNotProjectAgent
	ErrAlreadyProjectAgent = history.ErrAlreadyProjectAgent
	ErrConversationActive  = history.ErrConversationActive
	ErrNotResponsible      = history.ErrNotResponsible
	ErrWorkReused          = history.ErrWorkReused
)

const (
	AssignmentRequestPrefix = "project-assignment:"
	AgentTurnRequestPrefix  = "project-turn:"
	MaxProjectName          = 64
	MaxInstruction          = 16384
	MaxAgentRunID           = MaxRequestID - len(AssignmentRequestPrefix)
)

type AgentRunOptions struct {
	ID                 string
	Model              inference.Config
	Placement          SessionPlacement
	Name               string
	Machine            string
	beforeAssignment   func(context.Context, string) error
	codingConversation bool
	placedSession      bool
	ExpectedRunID      string
	Skill              string
	Attachments        []string
	Questions          bool
	questionOrigin     string
	continuationOwner  string
	ScheduleTitle      func(func(context.Context))
	Observe            func(Event)
}

func (opt AgentRunOptions) chatSkills() []string {
	if opt.Skill == "" {
		return nil
	}
	return []string{opt.Skill}
}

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

func (rt *Runtime) AttachToProject(ctx context.Context, projectID string) (ProjectWorkspace, error) {
	var w ProjectWorkspace
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		w, err = s.AttachWorkspace(ctx, workspace, projectID)
		return err
	})
	return w, err
}

func (rt *Runtime) Projects(ctx context.Context) ([]Project, error) {
	var out []Project
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		out, err = s.Projects(ctx)
		return err
	})
	return out, err
}

func (rt *Runtime) ProjectByName(ctx context.Context, name string) (Project, error) {
	var p Project
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		p, err = s.ProjectByName(ctx, name)
		return err
	})
	return p, err
}

func (rt *Runtime) ProjectHere(ctx context.Context) (Project, error) {
	var p Project
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		p, err = s.WorkspaceProject(ctx, workspace)
		return err
	})
	return p, err
}

func (rt *Runtime) AddProjectAgent(ctx context.Context, projectID, assistantID string) (ProjectAgent, error) {
	var a ProjectAgent
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.AddProjectAgent(ctx, projectID, assistantID)
		return err
	})
	return a, err
}

func (rt *Runtime) RemoveProjectAgent(ctx context.Context, projectID, assistantID string) (ProjectAgent, error) {
	var a ProjectAgent
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.RemoveProjectAgent(ctx, projectID, assistantID)
		return err
	})
	return a, err
}

func (rt *Runtime) InspectProject(ctx context.Context, projectID string) (ProjectView, error) {
	var v ProjectView
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		v, err = s.ViewProject(ctx, projectID)
		return err
	})
	return v, err
}

func (rt *Runtime) ConversationAttribution(ctx context.Context, conversation string) (ConversationAttribution, error) {
	var a ConversationAttribution
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		a, err = s.Attribution(ctx, workspace, conversation)
		return err
	})
	return a, err
}

func (rt *Runtime) TakeOver(ctx context.Context, projectID, assistantID, conversation string) (AgentWork, error) {
	var w AgentWork
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		w, err = s.TakeOver(ctx, workspace, projectID, assistantID, conversation)
		return err
	})
	return w, err
}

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
		req := Request{Prompt: assignmentPrompt(b, instruction, ""), Model: opt.Model, RequestID: requestID, Retain: true, Background: opt.Machine == "", ScheduleTitle: opt.ScheduleTitle,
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
		req := Request{Prompt: agentTurnPrompt(b, message), Model: opt.Model, RequestID: requestID, Retain: true, Background: true,
			Conversation: b.Work.ConversationID, NextTurn: true, ExpectedRunID: opt.ExpectedRunID, projectTurnWorkID: b.Work.ID}
		return b, req, err
	})
}

func conversationActive(conversation, live string) error {
	return fmt.Errorf("conversation %s is working in run %s: %w", conversation, live, ErrConversationActive)
}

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
		run.RunID, run.ConversationID = refused.RunID, refused.ConversationID
		link(run.RunID)
	}
	if refused, ok := errors.AsType[*RefusalError](err); ok && refused.Reason == RefusedConversationLive {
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

func agentIntro(p *strings.Builder, b history.AgentBrief) {
	fmt.Fprintf(p, "You are %q (assistant ID %s), a project agent of project %q (project ID %s).\n\n",
		b.Assistant.Name, b.Assistant.ID, b.Project.Name, b.Project.ID)
	p.WriteString(history.MemoryContext(b.Memory))
}

const assignmentPromptEnd = "\n\nDo it, then report what you did and what remains."

func assignmentPromptHeader(workID string) string {
	return "The user assigned you this work (assignment " + workID + ") in this workspace:\n"
}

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

func agentTurnPrompt(b history.AgentBrief, message string) string {
	var p strings.Builder
	agentIntro(&p, b)
	fmt.Fprintf(&p, "You are now responsible for the next step of this conversation (work %s). Earlier turns may have been done directly by the user or by another agent; they remain theirs.\n\nThe user's message:\n%s", b.Work.ID, message)
	return p.String()
}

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
