package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// StartJob submits a command over the local socket. It never retries; to
// resolve an uncertain start, explicitly resend with the same request ID.
func (c *Client) StartJob(ctx context.Context, req wire.StartJobRequest) (wire.StartJobResponse, error) {
	var response wire.StartJobResponse
	body, err := json.Marshal(req)
	if err != nil {
		return response, err
	}
	err = c.call(ctx, http.MethodPost, "/v1/jobs", body, &response)
	return response, err
}

// ListJobs discovers recent jobs on the local socket, newest accepted
// first. Pass zero for the server's default limit.
func (c *Client) ListJobs(ctx context.Context, limit int) (wire.JobsResponse, error) {
	var response wire.JobsResponse
	path := "/v1/jobs"
	if limit != 0 {
		path += "?limit=" + strconv.Itoa(limit)
	}
	err := c.call(ctx, http.MethodGet, path, nil, &response)
	return response, err
}

// JobStatus reads the current state from the host's workspace.
func (c *Client) JobStatus(ctx context.Context, id string) (wire.Job, error) {
	return c.job(ctx, http.MethodGet, id, "")
}

// StopJob requests a stop without waiting for the job to settle.
func (c *Client) StopJob(ctx context.Context, id string) (wire.Job, error) {
	return c.job(ctx, http.MethodPost, id, "/stop")
}

func (c *Client) job(ctx context.Context, method, id, suffix string) (wire.Job, error) {
	var job wire.Job
	path, err := jobPath(id, suffix)
	if err != nil {
		return job, err
	}
	err = c.call(ctx, method, path, nil, &job)
	return job, err
}

// JobOutput reads the retained bytes from an offset, including omission
// markers. Use Next as the offset for the next read.
func (c *Client) JobOutput(ctx context.Context, id string, from int64) (wire.JobOutput, error) {
	var output wire.JobOutput
	path, err := jobPath(id, "/output?from="+strconv.FormatInt(from, 10))
	if err != nil {
		return output, err
	}
	err = c.call(ctx, http.MethodGet, path, nil, &output)
	return output, err
}

func jobPath(id, suffix string) (string, error) {
	if id == "" {
		return "", errors.New("empty job ID")
	}
	return "/v1/jobs/" + url.PathEscape(id) + suffix, nil
}
