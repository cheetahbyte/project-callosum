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

type (
	Assistant          = history.Assistant
	Responsibility     = history.Responsibility
	AssistantWork      = history.AssistantWork
	AssistantView      = history.AssistantView
	ResponsibilityView = history.ResponsibilityView
)

var (
	ErrAssistantNotFound       = history.ErrAssistantNotFound
	ErrAssistantExists         = history.ErrAssistantExists
	ErrAssistantArchived       = history.ErrAssistantArchived
	ErrAssistantInUse          = history.ErrAssistantInUse
	ErrResponsibilityNotFound  = history.ErrResponsibilityNotFound
	ErrResponsibilityEnded     = history.ErrResponsibilityEnded
	ErrResponsibilityElsewhere = history.ErrResponsibilityElsewhere
	ErrTriggerReused           = history.ErrTriggerReused
	ErrAssistantFile           = history.ErrAssistantFile
	ErrAssistantFilesLegacy    = history.ErrAssistantFilesLegacy
	ErrAssistantProfileChanged = history.ErrAssistantProfileChanged
)

const (
	MaxAssistantName = 64
	MaxObjective     = 4096
	MaxTriggerID     = MaxRequestID - len(TriggerRequestPrefix)
)

const TriggerRequestPrefix = "assistant-trigger:"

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

func (rt *Runtime) Assistants(ctx context.Context) ([]Assistant, error) {
	var out []Assistant
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		out, err = s.Assistants(ctx)
		return err
	})
	return out, err
}

func (rt *Runtime) AssistantByName(ctx context.Context, name string) (Assistant, error) {
	var a Assistant
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		a, err = s.AssistantByName(ctx, name)
		return err
	})
	return a, err
}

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

func (rt *Runtime) EndResponsibility(ctx context.Context, responsibilityID string) (Responsibility, error) {
	var r Responsibility
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		r, err = s.EndResponsibility(ctx, workspace, responsibilityID)
		return err
	})
	return r, err
}

func (rt *Runtime) Remember(ctx context.Context, assistantID, text string) error {
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return &inference.InputError{Field: "memory", Message: "memory must be non-blank UTF-8 text"}
	}
	store, err := rt.openStore(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	return store.Remember(ctx, assistantID, text)
}

func (rt *Runtime) MemoryPath(ctx context.Context, assistantID string) (string, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	return store.MemoryPath(ctx, assistantID)
}

func (rt *Runtime) MigrateAssistantFiles(ctx context.Context) (int, error) {
	store, err := rt.openStore(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = store.Close() }()
	return store.MigrateAssistantFiles(ctx)
}

func (rt *Runtime) InspectAssistant(ctx context.Context, assistantID string) (AssistantView, error) {
	var v AssistantView
	err := rt.withHistory(ctx, func(s *history.Store, _ string) (err error) {
		v, err = s.ViewAssistant(ctx, assistantID)
		return err
	})
	return v, err
}

type TriggerOptions struct {
	TriggerID string
	Model     inference.Config
	Observe   func(Event)
}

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
		work.RunID, work.ConversationID = refused.RunID, refused.ConversationID
	}
	if work.RunID != "" {
		if w, rerr := store.AssistantWork(read, triggerID); rerr == nil {
			work = w
		}
	}
	return work, result, err
}

func (rt *Runtime) duplicateTrigger(ctx context.Context, store *history.Store, triggerID string) (AssistantWork, inference.Result, error) {
	w, err := store.AssistantWork(ctx, triggerID)
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	dup := &history.DuplicateError{RunID: w.RunID, ConversationID: w.ConversationID, Outcome: w.Outcome}
	return w, inference.Result{}, &RefusalError{Reason: RefusedDuplicate, RunID: w.RunID, ConversationID: w.ConversationID, Outcome: w.Outcome, Err: dup}
}

func assistantPrompt(b history.WorkBrief, instruction string) string {
	var p strings.Builder
	fmt.Fprintf(&p, "You are the persistent assistant %q (assistant ID %s). Work was triggered on one of your responsibilities in this workspace.\n\n",
		b.Assistant.Name, b.Assistant.ID)
	fmt.Fprintf(&p, "Responsibility %s:\n%s\n\n", b.Responsibility.ID, b.Responsibility.Objective)
	p.WriteString(history.MemoryContext(b.Memory))
	if instruction == "" {
		instruction = "Work on this responsibility now, then report what you did and what remains."
	}
	p.WriteString(instruction)
	return p.String()
}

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
