package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// ErrNoSkills reports a host that takes no skill with a message.
var ErrNoSkills = errors.New("the host does not take skills")

// Skills lists the skills of the host's user, which a main chat message can name.
func (c *Client) Skills(ctx context.Context) (runtime.SkillsView, error) {
	var view runtime.SkillsView
	err := c.call(ctx, http.MethodGet, "/v1/skills", nil, &view)
	return view, err
}

// AssistantProjectTurns returns the saved transcript of project work that an
// assistant's main chat started, by the work's run ID.
func (c *Client) AssistantProjectTurns(ctx context.Context, assistantID, runID string) (runtime.ConversationView, error) {
	var view runtime.ConversationView
	if runID == "" {
		return view, errors.New("empty run ID")
	}
	path, err := assistantPath(assistantID, "/work/"+url.PathEscape(runID))
	if err != nil {
		return view, err
	}
	err = c.call(ctx, http.MethodGet, path, nil, &view)
	return view, err
}
