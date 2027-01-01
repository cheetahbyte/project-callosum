package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type (
	DetailedTurn struct {
		RunID          string          `json:"run_id"`
		Position       int64           `json:"position"`
		StartedAt      time.Time       `json:"started_at"`
		Prompt         string          `json:"prompt"`
		Notification   bool            `json:"notification,omitempty"`
		Steering       []SavedSteering `json:"steering"`
		Outcome        string          `json:"outcome"`
		Failure        string          `json:"failure,omitempty"`
		Answer         string          `json:"answer"`
		CommentaryEnds []int           `json:"commentary_ends,omitempty"`
		ElapsedMS      *int64          `json:"elapsed_ms,omitempty"`
		Activity       []ToolActivity  `json:"activity_summary,omitempty"`
		ChangedPaths   []string        `json:"changed_paths,omitempty"`
		Retained       bool            `json:"retained"`
		Compacted      bool            `json:"compacted,omitempty"`
		Replies        []SavedReply    `json:"replies"`
	}
	SavedSteering struct {
		RequestID string `json:"request_id,omitempty"`
		State     string `json:"state"`
		Content   string `json:"content"`

		Notification bool `json:"notification,omitempty"`
	}
	SavedReply struct {
		RequestID string      `json:"request_id"`
		Text      string      `json:"text,omitempty"`
		Calls     []SavedCall `json:"calls,omitempty"`
	}
	SavedCall struct {
		OperationID      string       `json:"operation_id,omitempty"`
		Tool             string       `json:"tool"`
		State            string       `json:"state"`
		Outcome          string       `json:"outcome,omitempty"`
		Effect           string       `json:"effect,omitempty"`
		ChangedPath      string       `json:"changed_path,omitempty"`
		ShellStatus      string       `json:"shell_status,omitempty"`
		ExitCode         *int         `json:"exit_code,omitempty"`
		Arguments        string       `json:"arguments,omitempty"`
		ArgumentsOmitted bool         `json:"arguments_omitted,omitempty"`
		Result           *SavedResult `json:"result,omitempty"`
	}
	SavedResult struct {
		Content   string `json:"content"`
		Bytes     int    `json:"bytes"`
		Truncated bool   `json:"truncated,omitempty"`
		IsError   bool   `json:"is_error,omitempty"`
	}
	TurnsOptions struct {
		Limit  int
		Before int64
	}
	TurnsPage struct {
		Turns []DetailedTurn `json:"turns"`
		Next  int64          `json:"next,omitempty"`
	}
	ContextUsage struct {
		Bytes        int             `json:"bytes"`
		Limit        int             `json:"limit"`
		WindowTokens int             `json:"window_tokens,omitempty"`
		User         int             `json:"user"`
		Assistant    int             `json:"assistant"`
		Calls        int             `json:"calls"`
		Results      int             `json:"results"`
		Images       int             `json:"images"`
		Masked       int             `json:"masked"`
		MaskedBytes  int             `json:"masked_bytes"`
		LastRequest  *ContextRequest `json:"last_request,omitempty"`
	}
	ContextRequest struct {
		Input      int64 `json:"input"`
		CacheRead  int64 `json:"cache_read"`
		CacheWrite int64 `json:"cache_write"`
	}
	Subagent struct {
		RunID       string    `json:"run_id"`
		Name        string    `json:"name"`
		ParentRunID string    `json:"parent_run_id"`
		Brief       string    `json:"brief,omitempty"`
		Depth       int       `json:"depth"`
		Status      string    `json:"status"`
		AgentID     string    `json:"agent_id,omitempty"`
		Model       string    `json:"model,omitempty"`
		StartedAt   time.Time `json:"started_at"`
		Tokens      int64     `json:"tokens,omitempty"`
	}
	QueueSettings struct {
		Upstream    string   `json:"upstream,omitempty"`
		Model       string   `json:"model,omitempty"`
		Effort      string   `json:"effort,omitempty"`
		Skills      []string `json:"skills,omitempty"`
		Attachments []string `json:"attachments,omitempty"`
		MCPServers  []string `json:"mcp_servers,omitempty"`
		Retain      bool     `json:"retain,omitempty"`
		Detail      bool     `json:"detail,omitempty"`
		Questions   bool     `json:"questions,omitempty"`
		ReadOnly    bool     `json:"read_only,omitempty"`
		Background  bool     `json:"background,omitempty"`
	}
	EnqueueRequest struct {
		RequestID  string        `json:"request_id"`
		AfterRunID string        `json:"after_run_id"`
		Message    string        `json:"message"`
		Settings   QueueSettings `json:"settings"`
	}
	QueuedMessage struct {
		ID           string    `json:"id"`
		RequestID    string    `json:"request_id"`
		Message      string    `json:"message"`
		Notification bool      `json:"notification,omitempty"`
		State        string    `json:"state"`
		HoldReason   string    `json:"hold_reason,omitempty"`
		RunID        string    `json:"run_id,omitempty"`
		CreatedAt    time.Time `json:"created_at"`
		UpdatedAt    time.Time `json:"updated_at"`
	}
	Queue struct {
		LiveRunID string          `json:"live_run_id,omitempty"`
		SendNowID string          `json:"send_now_id,omitempty"`
		Messages  []QueuedMessage `json:"messages"`
	}
)

func (c *Client) Turns(ctx context.Context, conversationID string, opts TurnsOptions) (TurnsPage, error) {
	q := url.Values{}
	if opts.Limit != 0 {
		q.Set("limit", strconv.Itoa(opts.Limit))
	}
	if opts.Before != 0 {
		q.Set("before", strconv.FormatInt(opts.Before, 10))
	}
	var view struct {
		Version int `json:"version"`
		TurnsPage
	}
	err := c.conversationCall(ctx, http.MethodGet, conversationID, "/turns?"+q.Encode(), nil, &view)
	return view.TurnsPage, versioned(err, &view.Version)
}

func (c *Client) Operation(ctx context.Context, runID, operationID string) (SavedCall, error) {
	if runID == "" || operationID == "" {
		return SavedCall{}, errors.New("empty run or operation ID")
	}
	var view struct {
		Version int       `json:"version"`
		Call    SavedCall `json:"call"`
	}
	err := c.t.Call(ctx, http.MethodGet, "/v1/runs/"+url.PathEscape(runID)+"/operations/"+url.PathEscape(operationID), nil, &view)
	return view.Call, versioned(err, &view.Version)
}

func (c *Client) ContextUsage(ctx context.Context, conversationID string) (ContextUsage, error) {
	var view struct {
		Version int `json:"version"`
		ContextUsage
	}
	err := c.conversationCall(ctx, http.MethodGet, conversationID, "/context", nil, &view)
	return view.ContextUsage, versioned(err, &view.Version)
}

func (c *Client) HandoffRecord(ctx context.Context, conversationID string) (string, error) {
	var view struct {
		Version int    `json:"version"`
		Record  string `json:"record"`
	}
	err := c.conversationCall(ctx, http.MethodGet, conversationID, "/handoff", nil, &view)
	return view.Record, versioned(err, &view.Version)
}

type (
	TransferRequest struct {
		Instructions string `json:"instructions,omitempty"`
	}
	Compaction struct {
		ThroughRunID string `json:"through_run_id"`
		Summary      string `json:"summary"`
		BeforeBytes  int    `json:"before_bytes"`
		AfterBytes   int    `json:"after_bytes"`
	}
)

func (c *Client) Compact(ctx context.Context, conversationID string, req TransferRequest) (Compaction, error) {
	var view struct {
		Version int `json:"version"`
		Compaction
	}
	err := c.conversationCall(ctx, http.MethodPost, conversationID, "/compact", req, &view)
	return view.Compaction, versioned(err, &view.Version)
}

func (c *Client) SummarizeHandoff(ctx context.Context, conversationID string, req TransferRequest) (string, error) {
	var view struct {
		Version int    `json:"version"`
		Summary string `json:"summary"`
	}
	err := c.conversationCall(ctx, http.MethodPost, conversationID, "/handoff", req, &view)
	return view.Summary, versioned(err, &view.Version)
}

func (c *Client) Subagents(ctx context.Context, conversationID string) ([]Subagent, error) {
	var view struct {
		Version   int        `json:"version"`
		Subagents []Subagent `json:"subagents"`
	}
	err := c.conversationCall(ctx, http.MethodGet, conversationID, "/subagents", nil, &view)
	return view.Subagents, versioned(err, &view.Version)
}

func (c *Client) StopSubagent(ctx context.Context, runID string) error {
	if runID == "" {
		return errors.New("empty run ID")
	}
	return c.t.Call(ctx, http.MethodPost, "/v1/subagents/"+url.PathEscape(runID)+"/stop", nil, &struct{}{})
}

func (c *Client) Queue(ctx context.Context, conversationID string) (Queue, error) {
	var view struct {
		Version int `json:"version"`
		Queue
	}
	err := c.conversationCall(ctx, http.MethodGet, conversationID, "/queue", nil, &view)
	return view.Queue, versioned(err, &view.Version)
}

func (c *Client) Enqueue(ctx context.Context, conversationID string, req EnqueueRequest) (QueuedMessage, error) {
	var m QueuedMessage
	err := c.conversationCall(ctx, http.MethodPost, conversationID, "/queue", req, &m)
	return m, err
}

func (c *Client) EditQueued(ctx context.Context, conversationID, id, message string) (QueuedMessage, error) {
	return c.queued(ctx, http.MethodPut, conversationID, id, "", map[string]string{"message": message})
}

func (c *Client) DiscardQueued(ctx context.Context, conversationID, id string) (QueuedMessage, error) {
	return c.queued(ctx, http.MethodDelete, conversationID, id, "", nil)
}

func (c *Client) ReleaseQueued(ctx context.Context, conversationID, id string) (QueuedMessage, error) {
	return c.queued(ctx, http.MethodPost, conversationID, id, "/release", nil)
}

func (c *Client) queued(ctx context.Context, method, conversationID, id, suffix string, body any) (QueuedMessage, error) {
	if id == "" {
		return QueuedMessage{}, errors.New("empty queued message ID")
	}
	var m QueuedMessage
	err := c.conversationCall(ctx, method, conversationID, "/queue/"+url.PathEscape(id)+suffix, body, &m)
	return m, err
}

func (c *Client) StartJob(ctx context.Context, req StartJobRequest) (Job, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Job{}, err
	}
	var out struct {
		Job Job `json:"job"`
	}
	err = c.t.Call(ctx, http.MethodPost, "/v1/jobs", body, &out)
	return out.Job, err
}

func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	var out struct {
		Jobs []Job `json:"jobs"`
	}
	err := c.t.Call(ctx, http.MethodGet, "/v1/jobs?detail=true", nil, &out)
	return out.Jobs, err
}

func (c *Client) JobOutput(ctx context.Context, id string, from int64) (JobOutput, error) {
	var out JobOutput
	if id == "" {
		return out, errors.New("empty job ID")
	}
	err := c.t.Call(ctx, http.MethodGet, "/v1/jobs/"+url.PathEscape(id)+"/output?from="+strconv.FormatInt(from, 10), nil, &out)
	return out, err
}

func (c *Client) StopJob(ctx context.Context, id string) (Job, error) {
	var out Job
	if id == "" {
		return out, errors.New("empty job ID")
	}
	err := c.t.Call(ctx, http.MethodPost, "/v1/jobs/"+url.PathEscape(id)+"/stop", nil, &out)
	return out, err
}

func (c *Client) MCPServers(ctx context.Context) ([]string, error) {
	view, err := c.integrations(ctx, map[string]string{"action": "integrations"})
	names := make([]string, len(view.Servers))
	for i, s := range view.Servers {
		names[i] = s.Name
	}
	return names, err
}

func (c *Client) CheckMCPServer(ctx context.Context, name string) ([]string, error) {
	view, err := c.integrations(ctx, map[string]string{"action": "test-integration", "server": name})
	return view.Tools, err
}

type integrationsView struct {
	Version int `json:"version"`
	Servers []struct {
		Name string `json:"name"`
	} `json:"servers"`
	Tools []string `json:"tools"`
}

func (c *Client) integrations(ctx context.Context, req map[string]string) (integrationsView, error) {
	var view integrationsView
	body, err := json.Marshal(req)
	if err != nil {
		return view, err
	}
	err = c.t.Call(ctx, http.MethodPost, "/v1/assistants/manage", body, &view)
	return view, versioned(err, &view.Version)
}

func (c *Client) conversationCall(ctx context.Context, method, id, suffix string, in, out any) error {
	if id == "" {
		return errors.New("empty conversation ID")
	}
	var body []byte
	if in != nil {
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	return c.t.Call(ctx, method, "/v1/conversations/"+url.PathEscape(id)+suffix, body, out)
}

func versioned(err error, version *int) error {
	if err != nil {
		return err
	}
	return checkVersion(*version)
}
