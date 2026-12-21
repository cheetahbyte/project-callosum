package runtime

import (
	"context"
	"fmt"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

const (
	defaultAssistantFindLimit = 20
	maxAssistantFindLimit     = 100
	maxAssistantFindQuery     = 4096
)

// AssistantFindOptions selects a literal substring (ASCII case-insensitive,
// at most 4096 bytes) and optionally one assistant by exact name. Limit is
// 1 to 100 matches; zero uses 20.
type AssistantFindOptions struct {
	Query         string
	AssistantName string
	Limit         int
}

// AssistantWorkMatch is an exact link to an attributed run, with the matched
// fields identified but no conversation text.
type AssistantWorkMatch = history.AssistantWorkMatch

// AssistantFindResult contains the newest matches first (by run start time,
// then descending run ID). Truncated reports that more matches exist.
type AssistantFindResult struct {
	Matches   []AssistantWorkMatch
	Truncated bool
}

// FindAssistantWork searches prior terminal responsibility runs in this
// runtime's canonical workspace, including work on ended responsibilities.
// Only the saved objective and the user-facing answer can match. Unknown
// assistant names simply match nothing. Search does not start work, contact
// a model, or read or write memory.
func (rt *Runtime) FindAssistantWork(ctx context.Context, opt AssistantFindOptions) (AssistantFindResult, error) {
	if !validText(opt.Query, maxAssistantFindQuery) {
		return AssistantFindResult{}, &inference.InputError{Field: "query", Message: fmt.Sprintf("a search query is 1 to %d bytes of text", maxAssistantFindQuery)}
	}
	if opt.AssistantName != "" && !validName(opt.AssistantName) {
		return AssistantFindResult{}, &inference.InputError{Field: "assistant", Message: "invalid assistant name"}
	}
	limit := opt.Limit
	if limit == 0 {
		limit = defaultAssistantFindLimit
	}
	if limit < 1 || limit > maxAssistantFindLimit {
		return AssistantFindResult{}, &inference.InputError{Field: "limit", Message: fmt.Sprintf("search limit must be 1 to %d", maxAssistantFindLimit)}
	}
	var matches []AssistantWorkMatch
	err := rt.withHistory(ctx, func(s *history.Store, workspace string) (err error) {
		matches, err = s.FindAssistantWork(ctx, workspace, opt.Query, opt.AssistantName, limit+1)
		return err
	})
	if err != nil {
		return AssistantFindResult{}, err
	}
	if len(matches) > limit {
		return AssistantFindResult{Matches: matches[:limit:limit], Truncated: true}, nil
	}
	return AssistantFindResult{Matches: matches}, nil
}
