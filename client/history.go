package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"time"
)

const historyVersion = 1

type (
	ConversationSummary struct {
		ID        string    `json:"id"`
		Workspace string    `json:"workspace"`
		Project   string    `json:"project"`
		Title     string    `json:"title"`
		State     string    `json:"state"`
		Updated   time.Time `json:"updated"`
		SideOf    string    `json:"side_of,omitempty"`
	}
	Conversation struct {
		ID    string `json:"id"`
		Turns []Turn `json:"turns"`
	}
	Turn struct {
		RunID     string    `json:"run_id"`
		StartedAt time.Time `json:"started_at"`
		Prompt    string    `json:"prompt"`

		Notification bool `json:"notification,omitempty"`

		Steering []struct {
			State   string `json:"state"`
			Content string `json:"content"`

			Notification bool `json:"notification,omitempty"`
		} `json:"steering"`
		Outcome        string         `json:"outcome"`
		Failure        string         `json:"failure,omitempty"`
		Answer         string         `json:"answer"`
		CommentaryEnds []int          `json:"commentary_ends,omitempty"`
		ElapsedMS      *int64         `json:"elapsed_ms,omitempty"`
		Activity       []ToolActivity `json:"activity_summary,omitempty"`
		ChangedPaths   []string       `json:"changed_paths,omitempty"`
	}
	ToolActivity struct {
		Tool    string `json:"tool"`
		Action  string `json:"action,omitempty"`
		Count   int    `json:"count"`
		Failed  int    `json:"failed"`
		Unknown int    `json:"unknown"`
	}
)

func (c *Client) Conversations(ctx context.Context) ([]ConversationSummary, error) {
	var view struct {
		Version int                   `json:"version"`
		Threads []ConversationSummary `json:"threads"`
	}
	if err := c.t.Call(ctx, http.MethodGet, "/v1/threads", nil, &view); err != nil {
		return nil, err
	}
	return view.Threads, checkVersion(view.Version)
}

type ConversationsOptions struct {
	Workspace string
	Limit     int
	After     string
}

type ConversationsPage struct {
	Conversations []ConversationSummary
	Next          string
}

func (c *Client) ListConversations(ctx context.Context, opts ConversationsOptions) (ConversationsPage, error) {
	workspace := c.host.Workspace
	if opts.Workspace != "" {
		var err error
		if workspace, err = filepath.Abs(opts.Workspace); err != nil {
			return ConversationsPage{}, fmt.Errorf("resolve the workspace: %w", err)
		}
		if resolved, resolveErr := filepath.EvalSymlinks(workspace); resolveErr == nil {
			workspace = resolved
		}
	}
	q := url.Values{"workspace": {workspace}}
	if opts.After != "" {
		q.Set("before", opts.After)
	}
	if opts.Limit != 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	var view struct {
		Version int                   `json:"version"`
		Threads []ConversationSummary `json:"threads"`
		Next    int64                 `json:"next"`
	}
	if err := c.t.Call(ctx, http.MethodGet, "/v1/history?"+q.Encode(), nil, &view); err != nil {
		return ConversationsPage{}, err
	}
	page := ConversationsPage{Conversations: view.Threads}
	if view.Next != 0 {
		page.Next = strconv.FormatInt(view.Next, 10)
	}
	return page, checkVersion(view.Version)
}

func (c *Client) Conversation(ctx context.Context, id string) (Conversation, error) {
	if id == "" {
		return Conversation{}, errors.New("empty conversation ID")
	}
	var view struct {
		Version int `json:"version"`
		Conversation
	}
	if err := c.t.Call(ctx, http.MethodGet, "/v1/threads/"+url.PathEscape(id), nil, &view); err != nil {
		return Conversation{}, err
	}
	return view.Conversation, checkVersion(view.Version)
}

func (c *Client) LatestRun(ctx context.Context, conversationID string) (Snapshot, error) {
	return c.t.Conversation(ctx, conversationID)
}

func checkVersion(version int) error {
	if version != historyVersion {
		return fmt.Errorf("the host reports saved work in version %d; this client reads version %d", version, historyVersion)
	}
	return nil
}
