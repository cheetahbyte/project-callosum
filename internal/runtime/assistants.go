package runtime

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// Persistent assistants (spec 0021). An assistant is a named identity
// with memory the user gives it explicitly and responsibilities in a
// workspace. Work on a responsibility starts only when a client calls
// Trigger, directly or via an explicitly owned foreground check-in or repeat.
// Each trigger starts one ordinary agent run in the shared work history
// (ADR 0011): the assistant gains no tool, grant or approval, and runs
// never write memory.
type (
	// Assistant is a persistent identity with a unique name.
	Assistant = history.Assistant
	// Responsibility is an objective of an assistant in one workspace.
	Responsibility = history.Responsibility
	// Memory is an entry an assistant was told to remember, scoped to it
	// or to one of its responsibilities; a forgotten one is a tombstone.
	Memory = history.Memory
	// AssistantWork is one trigger and the run it started, with the run's
	// outcome as the history records it. RunID is empty while no run was
	// accepted for the trigger.
	AssistantWork = history.AssistantWork
	// AssistantView is everything recorded about an assistant.
	AssistantView = history.AssistantView
	// ResponsibilityView is a responsibility with its memory and work.
	ResponsibilityView = history.ResponsibilityView
)

// Errors about assistants. A trigger recorded before admission can remain
// visible without a run if its admission is refused.
var (
	ErrAssistantNotFound      = history.ErrAssistantNotFound
	ErrAssistantExists        = history.ErrAssistantExists
	ErrAssistantArchived      = history.ErrAssistantArchived
	ErrAssistantInUse         = history.ErrAssistantInUse
	ErrResponsibilityNotFound = history.ErrResponsibilityNotFound
	// ErrResponsibilityEnded refuses work and memory for an ended
	// responsibility, and ending it again.
	ErrResponsibilityEnded = history.ErrResponsibilityEnded
	// ErrResponsibilityElsewhere refuses using a responsibility from a
	// workspace other than the one it was assigned in.
	ErrResponsibilityElsewhere = history.ErrResponsibilityElsewhere
	ErrMemoryNotFound          = history.ErrMemoryNotFound
	// ErrTriggerReused refuses a trigger ID recorded for another
	// responsibility or a request ID already claimed by unrelated work.
	ErrTriggerReused = history.ErrTriggerReused
	// ErrForgetUnflushed: the entry is forgotten, but another reader kept
	// its text in the write-ahead log. Forgetting it again retries.
	ErrForgetUnflushed = history.ErrForgetUnflushed
)

// Limits of what a client gives an assistant, in bytes.
const (
	MaxAssistantName = 64
	MaxObjective     = 4096
	MaxMemoryText    = 4096
	// MaxTriggerID is the longest trigger ID: its run's request ID is
	// TriggerRequestPrefix followed by it.
	MaxTriggerID = MaxRequestID - len(TriggerRequestPrefix)
)

// TriggerRequestPrefix starts the request ID of the run a trigger starts,
// which is derived from the trigger ID alone.
const TriggerRequestPrefix = "assistant-trigger:"

// CreateAssistant records a new assistant called name, which must be
// unique, and returns its stable ID.
func (rt *Runtime) CreateAssistant(ctx context.Context, name string) (Assistant, error) {
	if !validName(name) {
		return Assistant{}, &inference.InputError{Field: "name", Message: fmt.Sprintf("an assistant name is 1 to %d printable bytes without surrounding space", MaxAssistantName)}
	}
	var a Assistant
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.CreateAssistant(ctx, name)
		return err
	})
	return a, err
}

// RemoveAssistant archives an idle assistant that has no active responsibilities
// or project memberships. History and notes stay, and its name is reserved.
func (rt *Runtime) RemoveAssistant(ctx context.Context, name string) (Assistant, error) {
	if !validName(name) {
		return Assistant{}, &inference.InputError{Field: "name", Message: fmt.Sprintf("an assistant name is 1 to %d printable bytes without surrounding space", MaxAssistantName)}
	}
	var a Assistant
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.RemoveAssistant(ctx, name)
		return err
	})
	return a, err
}

// Assistants lists the assistants of the data directory by name.
func (rt *Runtime) Assistants(ctx context.Context) ([]Assistant, error) {
	var out []Assistant
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		out, err = s.Assistants(ctx)
		return err
	})
	return out, err
}

// AssistantByName returns the assistant called name.
func (rt *Runtime) AssistantByName(ctx context.Context, name string) (Assistant, error) {
	var a Assistant
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.AssistantByName(ctx, name)
		return err
	})
	return a, err
}

// Assign gives assistant assistantID a responsibility with objective in
// the workspace of rt.
func (rt *Runtime) Assign(ctx context.Context, assistantID, objective string) (Responsibility, error) {
	if !validText(objective, MaxObjective) {
		return Responsibility{}, &inference.InputError{Field: "objective", Message: fmt.Sprintf("an objective is 1 to %d bytes of text", MaxObjective)}
	}
	var r Responsibility
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		r, err = s.Assign(ctx, assistantID, workspace, objective)
		return err
	})
	return r, err
}

// EndResponsibility ends a responsibility of the workspace of rt. It
// admits no new work or memory afterwards; its memory and earlier work
// stay. Ending it again is ErrResponsibilityEnded. A trigger that has
// not yet admitted its run cannot start it after the end.
func (rt *Runtime) EndResponsibility(ctx context.Context, responsibilityID string) (Responsibility, error) {
	var r Responsibility
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		r, err = s.EndResponsibility(ctx, workspace, responsibilityID)
		return err
	})
	return r, err
}

// Remember records text for an assistant: scoped to the assistant when
// responsibilityID is empty, else to that active responsibility of the
// assistant in the workspace of rt. It registers a managed Markdown note.
func (rt *Runtime) Remember(ctx context.Context, assistantID, responsibilityID, text string) (Memory, error) {
	if !validText(text, MaxMemoryText) {
		return Memory{}, &inference.InputError{Field: "memory", Message: fmt.Sprintf("a memory entry is 1 to %d bytes of text", MaxMemoryText)}
	}
	var m Memory
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		m, err = s.Remember(ctx, workspace, assistantID, responsibilityID, text)
		return err
	})
	return m, err
}

// Forget removes the managed note (or its legacy SQL text) and leaves a
// tombstone. New work no longer reads it as memory. Earlier conversation
// history is unchanged. For legacy text, see ErrForgetUnflushed.
func (rt *Runtime) Forget(ctx context.Context, memoryID string) (Memory, error) {
	var m Memory
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		m, err = s.Forget(ctx, memoryID)
		return err
	})
	return m, err
}

// MigrateMemory exports active legacy memory to Markdown and returns the
// number of notes newly migrated. It does not require a workspace.
func (rt *Runtime) MigrateMemory(ctx context.Context) (int, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = store.Close() }()
	return store.MigrateMemory(ctx)
}

// MemoryPath returns the absolute path of an active Markdown note by ID.
// It does not require a workspace.
func (rt *Runtime) MemoryPath(ctx context.Context, id string) (string, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.MemoryPath(ctx, id)
}

// InspectAssistant returns the identity, responsibilities, memory by scope
// (tombstones without text) and work of an assistant, each trigger with
// its run and that run's outcome as the shared history records it. It
// records nothing and starts nothing: an unfinished run whose process died
// reads as unfinished and not live until a durable run recovers it.
func (rt *Runtime) InspectAssistant(ctx context.Context, assistantID string) (AssistantView, error) {
	var v AssistantView
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		v, err = s.ViewAssistant(ctx, assistantID)
		return err
	})
	return v, err
}

// TriggerOptions are the choices of one trigger.
type TriggerOptions struct {
	// TriggerID names the trigger so that sending it again starts nothing
	// new (default: random), at most MaxTriggerID bytes.
	TriggerID string
	// Model chooses the model of the run, as Request.Model does.
	Model inference.Config
	// Observe, which may be nil, receives the events of the run.
	Observe func(Event)
}

// Trigger starts work on responsibility responsibilityID now: the one
// explicit entry point of assistant work. ctx must have a deadline, as for
// Run.
//
// In one store transaction it refuses an unknown responsibility
// (ErrResponsibilityNotFound), one of another workspace
// (ErrResponsibilityElsewhere) or an ended one (ErrResponsibilityEnded),
// before anything is recorded or sent; otherwise it records the trigger.
// It then starts an agent run through Run in a new conversation, whose
// prompt names the assistant and the objective and quotes the assistant's
// own memory and that responsibility's, never another responsibility's or
// forgotten text. The run's request ID is TriggerRequestPrefix and the
// trigger ID. The durable acceptance transaction checks the responsibility
// again and commits the link alongside the run. If the responsibility was
// ended in the meantime, the trigger remains recorded without a run.
//
// Sending a trigger ID again for which a run was accepted starts nothing:
// it returns a *RefusalError of reason RefusedDuplicate naming that run.
// A trigger whose run was not admitted (ErrWorkspaceBusy, a refusal, an
// invalid request) stays recorded without a run; sending its ID again
// tries to start it. Otherwise the result and error are those of Run, and
// the returned work names the trigger and its run.
func (rt *Runtime) Trigger(ctx context.Context, responsibilityID string, opt TriggerOptions) (AssistantWork, inference.Result, error) {
	return rt.trigger(ctx, responsibilityID, opt, (*history.Store).BeginAssistantWork, "")
}

type beginAssistantWork func(*history.Store, context.Context, string, string, string, string) (history.WorkBrief, error)

func (rt *Runtime) trigger(ctx context.Context, responsibilityID string, opt TriggerOptions, begin beginAssistantWork, instruction string) (AssistantWork, inference.Result, error) {
	triggerID := opt.TriggerID
	if triggerID == "" {
		triggerID = rand.Text()
	}
	if !validTriggerID(triggerID) {
		return AssistantWork{}, inference.Result{}, &inference.InputError{Field: "trigger", Message: "the trigger ID is invalid"}
	}
	requestID := TriggerRequestPrefix + triggerID
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	defer func() { _ = store.Close() }()
	brief, err := begin(store, ctx, workspace, responsibilityID, triggerID, requestID)
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	if brief.Work.RunID != "" {
		return rt.duplicateTrigger(ctx, store, triggerID)
	}
	work := brief.Work
	observe := func(e Event) {
		if e.Kind == EventAccepted && e.ParentRunID == "" && work.RunID == "" {
			work.RunID, work.ConversationID = e.Accepted.RunID, e.Accepted.ConversationID
		}
		if opt.Observe != nil {
			opt.Observe(e)
		}
	}
	req := Request{Prompt: assistantPrompt(brief, instruction), Model: opt.Model, RequestID: requestID}
	result, err := rt.run(ctx, req, triggerID, observe)
	read, cancel := rt.bounded(ctx)
	defer cancel()
	if refused, ok := errors.AsType[*RefusalError](err); ok && refused.Reason == RefusedDuplicate {
		// Accepted by another call meanwhile.
		work.RunID, work.ConversationID = refused.RunID, refused.ConversationID
	}
	if work.RunID != "" {
		// The outcome as the history recorded it.
		if w, rerr := store.AssistantWork(read, triggerID); rerr == nil {
			work = w
		}
	}
	return work, result, err
}

// duplicateTrigger refuses a trigger whose run was already accepted.
func (rt *Runtime) duplicateTrigger(ctx context.Context, store *history.Store, triggerID string) (AssistantWork, inference.Result, error) {
	w, err := store.AssistantWork(ctx, triggerID)
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	dup := &history.DuplicateError{RunID: w.RunID, ConversationID: w.ConversationID, Outcome: w.Outcome}
	return w, inference.Result{}, &RefusalError{Reason: RefusedDuplicate, RunID: w.RunID, ConversationID: w.ConversationID, Outcome: w.Outcome, Err: dup}
}

// assistantPrompt is the prompt of a triggered run. Memory is quoted as
// what the user asked the assistant to remember.
func assistantPrompt(b history.WorkBrief, instruction string) string {
	var p strings.Builder
	fmt.Fprintf(&p, "You are the persistent assistant %q (assistant ID %s). The user triggered work on one of your responsibilities in this workspace.\n\n",
		b.Assistant.Name, b.Assistant.ID)
	fmt.Fprintf(&p, "Responsibility %s:\n%s\n\n", b.Responsibility.ID, b.Responsibility.Objective)
	if len(b.Memory) == 0 {
		p.WriteString("You have no memory entries for this responsibility.\n\n")
	} else {
		p.WriteString("The user asked you to remember:\n")
		for _, m := range b.Memory {
			scope := "assistant"
			if m.ResponsibilityID != "" {
				scope = "this responsibility"
			}
			fmt.Fprintf(&p, "- (%s, memory %s) %s\n", scope, m.ID, m.Text)
		}
		p.WriteString("\n")
	}
	if instruction == "" {
		instruction = "Work on this responsibility now, then report what you did and what remains."
	}
	p.WriteString(instruction)
	return p.String()
}

// withHistory opens the store for one call with the canonical workspace.
func (rt *Runtime) withHistory(ctx context.Context, fn func(s *history.Store, workspace string) error) error {
	store, workspace, err := rt.openHistory(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return fn(store, workspace)
}

func validTriggerID(id string) bool { return ValidRequestID(id) && len(id) <= MaxTriggerID }

func validName(name string) bool {
	return name != "" && len(name) <= MaxAssistantName && strings.TrimSpace(name) == name && utf8.ValidString(name) &&
		strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

func validText(text string, limit int) bool {
	return strings.TrimSpace(text) != "" && len(text) <= limit && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}
