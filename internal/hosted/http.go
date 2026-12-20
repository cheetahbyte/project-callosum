package hosted

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

const (
	maxBody         = 1 << 20 // bytes in a start request
	maxRequestID    = 128
	bodyReadTimeout = 30 * time.Second
	frameBatch      = 128 // events taken from a log per lock
)

func (h *Host) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/runs", h.handleStart)
	mux.HandleFunc("GET /v1/runs/{id}", h.handleSnapshot)
	mux.HandleFunc("POST /v1/runs/{id}/cancel", h.handleCancel)
	mux.HandleFunc("GET /v1/runs/{id}/events", h.handleEvents)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		h.writeError(w, http.StatusNotFound, wire.CodeInvalidRequest, "no such endpoint")
	})
	return mux
}

func (h *Host) handleStart(w http.ResponseWriter, req *http.Request) {
	start, msg := h.decodeStart(w, req)
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	timeout := h.opts.DefaultTimeout
	if start.TimeoutMS > 0 {
		timeout = time.Duration(start.TimeoutMS) * time.Millisecond
	}
	sum := sha256.Sum256([]byte(start.Prompt))

	// The run's context derives from the host, never from req.
	ctx, cancel := context.WithTimeout(h.base, timeout)
	r, existing, ref := h.reserve(start, sum, cancel)
	if !existing && r != nil {
		go h.execute(ctx, r, start.Prompt)
	} else {
		cancel()
	}
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}

	select {
	case <-r.ready:
	case <-req.Context().Done():
		return // the client left; the run continues
	}
	r.mu.Lock()
	ref = r.refusal
	r.mu.Unlock()
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	status := http.StatusCreated
	if existing {
		status = http.StatusOK
	}
	h.writeJSON(w, status, wire.StartResponse{Run: r.snapshot(), Duplicate: existing})
}

// decodeStart reads and validates a start request. msg is a safe reason
// when it is invalid.
func (h *Host) decodeStart(w http.ResponseWriter, req *http.Request) (start wire.StartRequest, msg string) {
	rc := http.NewResponseController(w)
	// Best effort: bounds a stalled body, then restores the connection.
	_ = rc.SetReadDeadline(time.Now().Add(bodyReadTimeout))
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()

	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&start); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return start, "the request body is over 1 MiB"
		}
		return start, "the request body is not a valid start request"
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return start, "the request body has data after the start request"
	}
	switch {
	case !validRequestID(start.RequestID):
		return start, "request_id is required: at most 128 bytes of printable ASCII without spaces"
	case strings.TrimSpace(start.Prompt) == "":
		return start, "prompt is required"
	case start.TimeoutMS < 0:
		return start, "timeout_ms must not be negative"
	case start.TimeoutMS > h.opts.MaxTimeout.Milliseconds():
		return start, "timeout_ms is over the host's maximum of " + strconv.FormatInt(h.opts.MaxTimeout.Milliseconds(), 10)
	}
	return start, ""
}

func validRequestID(id string) bool {
	if id == "" || len(id) > maxRequestID {
		return false
	}
	for i := range len(id) {
		if id[i] <= ' ' || id[i] > '~' {
			return false
		}
	}
	return true
}

func (h *Host) handleSnapshot(w http.ResponseWriter, req *http.Request) {
	r := h.lookup(req.PathValue("id"))
	if r == nil {
		h.writeUnknown(w)
		return
	}
	h.writeJSON(w, http.StatusOK, r.snapshot())
}

func (h *Host) handleCancel(w http.ResponseWriter, req *http.Request) {
	r := h.lookup(req.PathValue("id"))
	if r == nil {
		h.writeUnknown(w)
		return
	}
	r.stop()
	r.cancel()
	h.writeJSON(w, http.StatusOK, r.snapshot())
}

// handleEvents streams a run's frames. The observer pulls from the run's
// log at its own pace; when it falls outside the retained window it gets a
// snapshot instead, so it never holds back the run or another observer.
func (h *Host) handleEvents(w http.ResponseWriter, req *http.Request) {
	var pos uint64
	hasPos := req.URL.Query().Has("after")
	if hasPos {
		var err error
		if pos, err = strconv.ParseUint(req.URL.Query().Get("after"), 10, 64); err != nil {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "after must be a cursor: a non-negative base-10 integer")
			return
		}
	}
	r := h.lookup(req.PathValue("id"))
	if r == nil {
		h.writeUnknown(w)
		return
	}

	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }() // best effort: the connection may be reused
	w.Header().Set("Content-Type", wire.ContentStream)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if h.flush(rc) != nil {
		return
	}
	enc := json.NewEncoder(w)
	for {
		r.mu.Lock()
		frames, end := r.log.next(pos, hasPos, frameBatch)
		changed := r.changed
		r.mu.Unlock()
		if len(frames) == 0 {
			select {
			case <-changed:
				continue
			case <-req.Context().Done():
				return
			}
		}
		for i := range frames {
			if rc.SetWriteDeadline(time.Now().Add(h.opts.WriteTimeout)) != nil || enc.Encode(&frames[i]) != nil {
				return
			}
		}
		if h.flush(rc) != nil || end {
			return
		}
		pos, hasPos = frames[len(frames)-1].Cursor, true
	}
}

func (h *Host) flush(rc *http.ResponseController) error {
	if err := rc.SetWriteDeadline(time.Now().Add(h.opts.WriteTimeout)); err != nil {
		return err
	}
	return rc.Flush()
}

func (h *Host) writeUnknown(w http.ResponseWriter) {
	h.writeError(w, http.StatusNotFound, wire.CodeUnknownRun, "no such run: it never existed, was evicted, or predates a host restart")
}

func (h *Host) writeError(w http.ResponseWriter, status int, code wire.ErrorCode, msg string) {
	h.writeJSON(w, status, wire.ErrorResponse{Error: wire.Error{Code: code, Message: msg}})
}

func (h *Host) writeJSON(w http.ResponseWriter, status int, v any) {
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(h.opts.WriteTimeout)) // best effort: drops a client that does not read
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }()      // best effort: the connection may be reused
	w.Header().Set("Content-Type", wire.ContentJSON)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client went away; nothing else to report
}
