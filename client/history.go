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

// historyVersion is the version of the saved-work views this package reads.
const historyVersion = 1

type (
	// ConversationSummary is a saved conversation in a list.
	ConversationSummary struct {
		ID        string    `json:"id"`
		Workspace string    `json:"workspace"` // the checkout it works in
		Project   string    `json:"project"`
		Title     string    `json:"title"`
		State     string    `json:"state"` // outcome of the latest turn, or "unfinished"
		Updated   time.Time `json:"updated"`
	}
	// Conversation is a saved conversation with its turns in order.
	Conversation struct {
		ID    string `json:"id"`
		Turns []Turn `json:"turns"`
	}
	// Turn is one prompt with its steering, work and answer.
	Turn struct {
		RunID     string    `json:"run_id"`
		StartedAt time.Time `json:"started_at"`
		Prompt    string    `json:"prompt"`
		Steering  []struct {
			State   string `json:"state"` // "pending", "delivered" or "undelivered"
			Content string `json:"content"`
		} `json:"steering"`
		Outcome string `json:"outcome"`           // as Result.Outcome, or "unfinished"
		Failure string `json:"failure,omitempty"` // why the run did not complete
		Answer  string `json:"answer"`
		// CommentaryEnds are the byte offsets in Answer where text written
		// between tool calls ends.
		CommentaryEnds []int          `json:"commentary_ends,omitempty"`
		ElapsedMS      *int64         `json:"elapsed_ms,omitempty"`
		Activity       []ToolActivity `json:"activity_summary,omitempty"`
		ChangedPaths   []string       `json:"changed_paths,omitempty"`
	}
	// ToolActivity counts a turn's operations with one tool.
	ToolActivity struct {
		Tool    string `json:"tool"`
		Action  string `json:"action,omitempty"`
		Count   int    `json:"count"`
		Failed  int    `json:"failed"`
		Unknown int    `json:"unknown"` // may or may not have taken effect
	}
)

// Conversations lists the most recent saved conversations of the host's data
// directory, newest first, at most 100. They include other workspaces; use
// OpenConversation to continue one of those, and ListConversations for all
// conversations of one workspace.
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

// ConversationsOptions selects a page of saved conversations.
type ConversationsOptions struct {
	// Workspace is the checkout whose conversations to list; default the
	// host's own. It matches exactly: a worktree is a workspace of its own,
	// and one that no longer exists can still be listed.
	Workspace string
	// Limit is at most 500; 0 selects the host's default of 200.
	Limit int
	// After is the Next of the previous page of the same workspace.
	After string
}

// ConversationsPage is one page of saved conversations. Next continues it as
// After and is empty at the end. A page can be shorter than Limit, even empty,
// before the end.
type ConversationsPage struct {
	Conversations []ConversationSummary
	Next          string
}

// ListConversations pages through all saved conversations of one workspace,
// most recently active first. No conversation appears twice. One that is used
// while you page moves to the front: list from the start again to see it.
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

// Conversation reads the transcript of a saved conversation of any workspace.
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

// LatestRun returns the latest run of a conversation this host continues. If
// it has not ended, Follow it from Latest.
func (c *Client) LatestRun(ctx context.Context, conversationID string) (Snapshot, error) {
	return c.t.Conversation(ctx, conversationID)
}

func checkVersion(version int) error {
	if version != historyVersion {
		return fmt.Errorf("the host reports saved work in version %d; this client reads version %d", version, historyVersion)
	}
	return nil
}
