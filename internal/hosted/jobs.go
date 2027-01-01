package hosted

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/jobs"
)

func (h *Host) socketJobs(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/jobs", h.jobRequest(h.startJob))
	mux.HandleFunc("GET /v1/jobs", h.jobRequest(h.listJobs))
	mux.HandleFunc("GET /v1/jobs/{id}", h.jobRequest(h.jobStatus))
	mux.HandleFunc("GET /v1/jobs/{id}/output", h.jobRequest(h.jobOutput))
	mux.HandleFunc("POST /v1/jobs/{id}/stop", h.jobRequest(h.stopJob))
}

func (h *Host) jobRequest(handle func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.jobs == nil {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "jobs need a durable host")
			return
		}
		if dir, err := h.opts.Runtime.Workspace(); err != nil || dir != h.info.Workspace {
			h.writeError(w, http.StatusConflict, wire.CodeWorkspaceMismatch, "the host workspace is no longer available")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		handle(w, r)
	}
}

const jobWriteTimeout = 30 * time.Second

func (h *Host) startJob(w http.ResponseWriter, r *http.Request) {
	var input wire.StartJobRequest
	if msg := decodeBody(w, r, &input, "job start request"); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	if input.TimeoutMS < 0 || input.TimeoutMS > jobs.MaxTimeout.Milliseconds() {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "invalid job timeout")
		return
	}
	if h.base.Err() != nil {
		h.writeError(w, http.StatusServiceUnavailable, wire.CodeShuttingDown, "the host is shutting down")
		return
	}
	ctx, cancel := context.WithTimeout(h.base, jobWriteTimeout)
	defer cancel()
	j, duplicate, err := h.jobs.StartOnce(ctx, input.RequestID, jobs.Request{
		Workspace: h.info.Workspace, Command: input.Command, Timeout: time.Duration(input.TimeoutMS) * time.Millisecond,
	})
	if err != nil {
		h.jobError(w, err)
		return
	}
	status := http.StatusAccepted
	if duplicate {
		status = http.StatusOK
	}
	h.writeJSON(w, status, wire.StartJobResponse{Job: jobView(j), Duplicate: duplicate})
}

func (h *Host) listJobs(w http.ResponseWriter, r *http.Request) {
	limit := jobs.MaxRecentJobs
	if values, ok := r.URL.Query()["limit"]; ok {
		var err error
		limit, err = strconv.Atoi(values[0])
		if err != nil || len(values) != 1 {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "invalid job list limit")
			return
		}
	}
	rows, truncated, err := h.jobs.Recent(r.Context(), h.info.Workspace, limit)
	if err != nil {
		h.jobError(w, err)
		return
	}
	out := wire.JobsResponse{Jobs: make([]wire.Job, len(rows)), Truncated: truncated}
	for i, j := range rows {
		out.Jobs[i] = jobView(j)
		if r.URL.Query().Get("detail") == "true" {
			full, readErr := h.jobs.Status(r.Context(), h.info.Workspace, j.ID)
			if readErr != nil {
				h.jobError(w, readErr)
				return
			}
			out.Jobs[i] = jobView(full)
			out.Jobs[i].Command, out.Jobs[i].RunID, out.Jobs[i].StartedAt, out.Jobs[i].EndedAt = full.Command, full.RunID, full.StartedAt, full.EndedAt
		}
	}
	h.writeJSON(w, http.StatusOK, out)
}

func (h *Host) jobStatus(w http.ResponseWriter, r *http.Request) {
	j, err := h.jobs.Status(r.Context(), h.info.Workspace, r.PathValue("id"))
	if err != nil {
		h.jobError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, jobView(j))
}

func (h *Host) jobOutput(w http.ResponseWriter, r *http.Request) {
	var from int64
	if r.URL.Query().Has("from") {
		var err error
		from, err = strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		if err != nil || from < 0 {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "invalid output offset")
			return
		}
	}
	var b bytes.Buffer
	info, err := h.jobs.Output(r.Context(), h.info.Workspace, r.PathValue("id"), from, &b)
	if err != nil {
		h.jobError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, wire.JobOutput{Data: b.Bytes(), Next: info.Next, Omitted: info.Omitted})
}

func (h *Host) stopJob(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(h.base, jobWriteTimeout)
	defer cancel()
	j, err := h.jobs.RequestStop(ctx, h.info.Workspace, r.PathValue("id"))
	if err != nil {
		h.jobError(w, err)
		return
	}
	h.writeJSON(w, http.StatusOK, jobView(j))
}

func jobView(j jobs.Job) wire.Job {
	return wire.Job{ID: j.ID, State: string(j.State), ExitCode: j.ExitCode, OutputBytes: j.OutputBytes, OutputIncomplete: j.OutputIncomplete}
}

func (h *Host) jobError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		h.writeError(w, http.StatusNotFound, wire.CodeUnknownJob, "no such job in this workspace")
	case errors.Is(err, jobs.ErrInvalid), errors.Is(err, jobs.ErrAmbiguous):
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, err.Error())
	case errors.Is(err, jobs.ErrWorkspace):
		h.writeError(w, http.StatusConflict, wire.CodeWorkspaceMismatch, "the job workspace cannot be opened")
	case errors.Is(err, jobs.ErrRequestReused):
		h.writeError(w, http.StatusConflict, wire.CodeRequestConflict, "the request ID was already used with different job input")
	case errors.Is(err, jobs.ErrWorkspaceBusy):
		h.writeError(w, http.StatusTooManyRequests, wire.CodeBusy, err.Error())
	case errors.Is(err, jobs.ErrOwnerLost):
		h.writeError(w, http.StatusConflict, wire.CodeNotOwner, "the job lost its owner; it cannot be stopped")
	case errors.Is(err, jobs.ErrClosed), errors.Is(err, context.Canceled) && h.base.Err() != nil:
		h.writeError(w, http.StatusServiceUnavailable, wire.CodeShuttingDown, "the host is shutting down")
	default:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the job operation could not be confirmed")
	}
}
