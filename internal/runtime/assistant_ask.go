package runtime

import (
	"context"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

var ErrNoActiveResponsibility = errors.New("the assistant has no active responsibility in this checkout")

type AmbiguousResponsibilitiesError struct {
	Choices []Responsibility
}

func (e *AmbiguousResponsibilitiesError) Error() string {
	return "the assistant has multiple active responsibilities in this checkout"
}

func (e *AmbiguousResponsibilitiesError) Unwrap() error { return ErrResponsibilityAmbiguous }

func (rt *Runtime) FollowUpByName(ctx context.Context, name, prompt string, opt ResponsibilityFollowUpOptions) (AssistantWork, inference.Result, error) {
	var choices []Responsibility
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) error {
		a, err := s.AssistantByName(ctx, name)
		if err != nil {
			return err
		}
		choices, err = s.ActiveAssistantResponsibilities(ctx, workspace, a.ID)
		return err
	})
	if err != nil {
		return AssistantWork{}, inference.Result{}, err
	}
	switch len(choices) {
	case 0:
		return AssistantWork{}, inference.Result{}, ErrNoActiveResponsibility
	case 1:
		return rt.FollowUpResponsibility(ctx, choices[0].ID, prompt, opt)
	default:
		return AssistantWork{}, inference.Result{}, &AmbiguousResponsibilitiesError{Choices: choices}
	}
}
