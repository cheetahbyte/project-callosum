package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var ErrNoSkills = errors.New("the host does not take skills")

func (c *Client) Skills(ctx context.Context) (runtime.SkillsView, error) {
	var view runtime.SkillsView
	err := c.Call(ctx, http.MethodGet, "/v1/skills", nil, &view)
	return view, err
}

func (c *Client) AssistantProjectTurns(ctx context.Context, assistantID, runID string) (runtime.ConversationView, error) {
	var view runtime.ConversationView
	if runID == "" {
		return view, errors.New("empty run ID")
	}
	path, err := assistantPath(assistantID, "/work/"+url.PathEscape(runID))
	if err != nil {
		return view, err
	}
	err = c.Call(ctx, http.MethodGet, path, nil, &view)
	return view, err
}
