package runtime

import (
	"context"
	"errors"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// ErrNoActiveResponsibility means the assistant has no active responsibility
// in the current workspace.
var ErrNoActiveResponsibility = errors.New("the assistant has no active responsibility in this checkout")

// AmbiguousResponsibilitiesError lists the active choices for a named assistant
// in the current workspace.
type AmbiguousResponsibilitiesError struct {
	Choices []Responsibility
}

func (e *AmbiguousResponsibilitiesError) Error() string {
	return "the assistant has multiple active responsibilities in this checkout"
}

func (e *AmbiguousResponsibilitiesError) Unwrap() error { return ErrResponsibilityAmbiguous }

// FollowUpByName resolves the exact assistant name and requires a single
// active responsibility in this workspace. It continues that responsibility
// under the same rules as FollowUpResponsibility. As with Run, ctx must have
// a deadline.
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
		// Pin the selected ID. Admission refuses it if it ends; never resolve the name again.
		return rt.FollowUpResponsibility(ctx, choices[0].ID, prompt, opt)
	default:
		return AssistantWork{}, inference.Result{}, &AmbiguousResponsibilitiesError{Choices: choices}
	}
}
