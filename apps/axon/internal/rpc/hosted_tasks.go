package rpc

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/background"
	"github.com/cheetahbyte/axon/internal/core"
)

// A list row omits host paths. Output is fetched separately, by task ID.
type taskSummary struct {
	ID          string    `json:"id"`
	Command     string    `json:"command"`
	Description string    `json:"description,omitempty"`
	State       string    `json:"state"`
	ExitCode    int       `json:"exit_code"`
	Error       string    `json:"error,omitempty"`
	Started     time.Time `json:"started"`
	Ended       time.Time `json:"ended,omitzero"`
}

type taskListResult struct {
	Tasks []taskSummary `json:"tasks"`
}

type taskIDParams struct {
	ID string `json:"id"`
}

func (d *driver) hostedTasks(method string, raw json.RawMessage) (any, *protocolError) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	jobs := d.sess.Jobs
	if method == "task_list" {
		if p := params(raw, &struct{}{}); p != nil {
			return nil, p
		}
		result := taskListResult{Tasks: []taskSummary{}}
		if jobs != nil {
			list := jobs.List()
			result.Tasks = make([]taskSummary, len(list))
			for i, j := range list {
				result.Tasks[i] = taskSummary{
					ID: j.ID, Command: j.Command, Description: j.Description, State: j.State,
					ExitCode: j.ExitCode, Error: j.Error, Started: j.Started, Ended: j.Ended,
				}
			}
		}
		return result, nil
	}

	var req taskIDParams
	if p := params(raw, &req); p != nil {
		return nil, p
	}
	if strings.TrimSpace(req.ID) == "" {
		return nil, invalidParams("A background task id is required.")
	}
	if method == "task_stop" {
		if jobs != nil && jobs.Kill(req.ID) {
			return struct{}{}, nil
		}
		return nil, problem("not_found", "That task is not a running background command.")
	}
	if jobs != nil {
		for _, j := range jobs.List() {
			if j.ID != req.ID {
				continue
			}
			res := TaskOutputResult{Command: j.Command, LogPath: j.LogPath, Text: "Its output could not be saved."}
			if j.LogPath != "" {
				res.Text = background.LogTail(j.LogPath)
			}
			return res, nil
		}
	}
	return nil, problem("not_found", "No background command with that id.")
}

// Tasks lists detached commands in detach order. Their output is not included.
func (c *Client) Tasks(ctx context.Context) ([]core.JobInfo, error) {
	_, raw, err := c.call(ctx, "task_list", nil)
	if err != nil {
		return nil, err
	}
	var res taskListResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	jobs := make([]core.JobInfo, len(res.Tasks))
	for i, j := range res.Tasks {
		jobs[i] = core.JobInfo{
			ID: j.ID, Command: j.Command, Description: j.Description, State: j.State,
			ExitCode: j.ExitCode, Error: j.Error, Started: j.Started, Ended: j.Ended,
		}
	}
	return jobs, nil
}

// StopTask requests that the host stop a running detached command.
func (c *Client) StopTask(ctx context.Context, id string) error {
	_, _, err := c.call(ctx, "task_stop", taskIDParams{ID: id})
	return err
}

// TaskOutput reads a detached command's output tail on the host, by task ID.
func (c *Client) TaskOutput(ctx context.Context, id string) (TaskOutputResult, error) {
	_, raw, err := c.call(ctx, "task_output", taskIDParams{ID: id})
	if err != nil {
		return TaskOutputResult{}, err
	}
	var res TaskOutputResult
	err = json.Unmarshal(raw, &res)
	return res, err
}
