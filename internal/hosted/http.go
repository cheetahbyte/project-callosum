package hosted

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/requestid"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	maxBody         = 1 << 20 // bytes in a start request
	maxRequestID    = 128
	bodyReadTimeout = 30 * time.Second
	frameBatch      = 128 // events taken from a log per lock
)

func (h *Host) routes() http.Handler {
	mux := h.mux()
	h.socketJobs(mux)
	mux.HandleFunc("GET /v1/runs/{id}/operations", h.handleOperations)
	mux.HandleFunc("GET /v1/history", h.handleHistory)
	mux.HandleFunc("POST /v1/local-chats", h.handleLocalChat)
	mux.HandleFunc("GET /v1/local-chats/{run}/commands", h.handleCommands)
	mux.HandleFunc("POST /v1/project-agent-turns", h.handleAgentTurn)
	mux.HandleFunc("GET /v1/usage", func(w http.ResponseWriter, r *http.Request) {
		if h.opts.Runtime == nil {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "provider usage needs a durable host")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h.writeJSON(w, http.StatusOK, h.opts.Runtime.ProviderUsage(r.Context()))
	})
	if h.access != nil {
		h.socketAdmin(mux)
	}
	return mux
}

// mux serves the host's routes, shared by the socket and remote clients.
func (h *Host) mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/host", func(w http.ResponseWriter, _ *http.Request) {
		h.writeJSON(w, http.StatusOK, h.hostInfo())
	})
	mux.HandleFunc("GET /v1/runs", func(w http.ResponseWriter, req *http.Request) {
		h.writeJSON(w, http.StatusOK, wire.RunsResponse{Runs: h.activeRuns(req.Context())})
	})
	mux.HandleFunc("GET /v1/conversations/{id}", h.handleConversation)
	h.assistantRoutes(mux)
	h.somaRoutes(mux)
	mux.HandleFunc("POST /v1/runs", h.handleStart)
	mux.HandleFunc("POST /v1/runs/{id}/steer", h.handleSteer)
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
	if strings.HasPrefix(start.RequestID, runtime.AgentTurnRequestPrefix) || strings.HasPrefix(start.RequestID, runtime.AssignmentRequestPrefix) ||
		strings.HasPrefix(start.RequestID, runtime.QueuedRequestPrefix) || strings.HasPrefix(start.RequestID, runtime.ProjectAgentChatRequestPrefix) || strings.HasPrefix(start.RequestID, runtime.AssistantChatRequestPrefix) {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "request_id uses a reserved prefix")
		return
	}
	h.start(w, req, start, agentTarget{})
}

// agentTarget selects who takes a turn: a project agent, or, without a
// project, an assistant in its main chat. The zero value is neither.
type agentTarget struct {
	localChat              bool
	project, assistant     string
	projectChat, questions bool
	files                  *upload                // sent with a main chat message, or nil
	queued                 *runtime.QueuedMessage // the queued message the turn starts, or nil
}

// mainChat is the assistant whose main chat the turn belongs to, or "".
func (t agentTarget) mainChat() string {
	if t.project != "" {
		return ""
	}
	return t.assistant
}

func (h *Host) handleAgentTurn(w http.ResponseWriter, req *http.Request) {
	var input wire.AgentTurnRequest
	msg := decodeBody(w, req, &input, "project agent turn request")
	if msg == "" {
		msg = h.validateStart(input.StartRequest)
	}
	if msg == "" {
		switch {
		case h.opts.Runtime == nil:
			msg = "project agent turns need a durable host"
		case input.Skill != "":
			msg = "skill selection is not supported on a project agent turn"
		case len(input.Attachments) > 0:
			msg = "attachments are not supported on a project agent turn"
		case input.ProjectID == "" || input.AssistantID == "":
			msg = "project_id and assistant_id are required"
		case len(input.ConversationID) != 32 || strings.Trim(input.ConversationID, "0123456789abcdef") != "":
			msg = "an exact conversation_id is required"
		case len(input.RequestID) > runtime.MaxAgentRunID:
			msg = "request_id is too long for a project agent turn"
		}
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	h.start(w, req, input.StartRequest, agentTarget{project: input.ProjectID, assistant: input.AssistantID})
}

// unsupportedStart says why this kind of host or client cannot use an
// option of start, or returns "". A main chat takes a skill from any client:
// it uses the skills of the host's user, never those of a workspace.
func unsupportedStart(start wire.StartRequest, mainChat, isRemote, durable bool) string {
	switch {
	case start.Skill != "" && isRemote && !mainChat:
		return "skill selection needs a local start"
	case len(start.Attachments) > 0 && (isRemote || !durable):
		// Paths of another machine mean nothing here, and must not read this one.
		return "attachments need a local start on a durable host"
	case durable:
		return ""
	case start.Skill != "":
		return "skill selection needs a durable host"
	case start.ConversationID != "":
		return "this host keeps no conversations; conversation_id needs a durable host"
	case start.Upstream != "" || start.Model != "" || start.Effort != "":
		return "model selection needs a durable host"
	}
	return ""
}

// start answers a start request. It returns the run holding the request ID,
// if any, which may not have started yet when the client left.
func (h *Host) start(w http.ResponseWriter, req *http.Request, start wire.StartRequest, target agentTarget) *run {
	_, isRemote := remote.PrincipalFrom(req.Context())
	ordinary := h.opts.Runtime != nil && target.assistant == "" && target.project == ""
	if !codingOptionsAllowed(start, ordinary, isRemote) {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "coding options need an ordinary local start on a durable host")
		return nil
	}
	if msg := unsupportedStart(start, target.mainChat() != "", isRemote, h.opts.Runtime != nil); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return nil
	}
	if start.Workspace != "" && !h.serves(start.Workspace) {
		h.writeError(w, http.StatusConflict, wire.CodeWorkspaceMismatch, "the host does not serve that workspace; see GET /v1/host")
		return nil
	}
	timeout := h.opts.DefaultTimeout
	if start.TimeoutMS > 0 {
		timeout = time.Duration(start.TimeoutMS) * time.Millisecond
	}
	if start.HandoffOf != "" {
		// A unique prefix and the exact source identify the same request.
		id, err := h.opts.Runtime.ResolveConversation(req.Context(), start.HandoffOf)
		if err != nil {
			h.writeStartRefusal(w, refusedStart(&runtime.RefusalError{
				Reason: runtime.RefusedHandoff, Err: err,
			}), isRemote)
			return nil
		}
		start.HandoffOf = id
	}
	key, sum := target.submission(start)

	var (
		r        *run
		existing bool
		ref      *refusal
	)
	accepted := h.accept(w, req, func() {
		// The run's context derives from the host, never from req.
		ctx, cancel := runtime.RunContext(h.base, timeout)
		ctx = scopeCommand(ctx, req)
		r, existing, ref = h.reserve(requestid.Key(ctx, key), sum, target.mainChat(), cancel)
		if !existing && r != nil {
			go h.execute(ctx, r, start, target)
		} else {
			cancel()
		}
	})
	if !accepted {
		return nil
	}
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return nil
	}
	reserved := r

	select {
	case <-r.ready:
	case <-req.Context().Done():
		return reserved // the client left; the run continues
	}
	r.mu.Lock()
	ref = r.refusal
	r.mu.Unlock()
	if ref != nil && ref.duplicate != "" {
		// The work history accepted the request ID: report that run.
		if r, ref = h.find(req.Context(), ref.duplicate); ref == nil {
			h.writeJSON(w, http.StatusOK, wire.StartResponse{Run: r.snapshotFor(req.Context()), Duplicate: true})
			return reserved
		}
	}
	if ref != nil {
		h.writeStartRefusal(w, ref, isRemote)
		return reserved
	}
	status := http.StatusCreated
	if existing {
		status = http.StatusOK
	}
	h.writeJSON(w, status, wire.StartResponse{Run: r.snapshotFor(req.Context()), Duplicate: existing})
	return reserved
}

// codingOptionsAllowed reports whether a start may use the coding options it
// sets. A paired client may only choose an exact machine for an ordinary start.
func codingOptionsAllowed(s wire.StartRequest, ordinary, isRemote bool) bool {
	if ordinary && isRemote && runtime.ValidExactMachine(s.Machine) {
		s.Machine = ""
	}
	return ordinary && !isRemote || !localCodingOptions(s)
}

// localCodingOptions reports options unavailable to named targets.
func localCodingOptions(s wire.StartRequest) bool {
	return s.Name != "" || s.Worktree || s.Revision != "" || s.Branch != "" || s.Machine != "" || len(s.Skills) > 0 ||
		s.MaxRequests != 0 || s.MaxCalls != 0 || s.Retain || s.MaxContextBytes != 0 || s.MCPServerFile != "" ||
		s.AskDuring != "" || s.FollowUpDuring != "" || s.HandoffOf != "" || s.NextTurn != nil || s.Questions
}

// requestSum identifies the start input without retaining it. Host workspace
// assertions are checked separately and are not part of the execution choices.
func requestSum(start wire.StartRequest) [sha256.Size]byte {
	start.RequestID, start.Workspace = "", ""
	data, _ := json.Marshal(start) // StartRequest holds only JSON primitives.
	return sha256.Sum256(data)
}

// decodeBody reads one JSON object of a request into v, refusing unknown
// fields and trailing data. msg is a safe reason when it is invalid.
func decodeBody(w http.ResponseWriter, req *http.Request, v any, what string) (msg string) {
	rc := http.NewResponseController(w)
	// Best effort: bounds a stalled body, then restores the connection.
	_ = rc.SetReadDeadline(time.Now().Add(bodyReadTimeout))
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()

	return decodeObject(http.MaxBytesReader(w, req.Body, maxBody), v, what)
}

// decodeObject is decodeBody for a body already bounded to maxBody.
func decodeObject(body io.Reader, v any, what string) (msg string) {
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return "the request body is over 1 MiB"
		}
		return "the request body is not a valid " + what
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return "the request body has data after the " + what
	}
	return ""
}

// decodeStart reads and validates a start request. msg is a safe reason
// when it is invalid.
func (h *Host) decodeStart(w http.ResponseWriter, req *http.Request) (start wire.StartRequest, msg string) {
	if msg = decodeBody(w, req, &start, "start request"); msg != "" {
		return start, msg
	}
	return start, h.validateStart(start)
}

func (h *Host) validateStart(start wire.StartRequest) string {
	switch {
	case !validRequestID(start.RequestID):
		return "request_id is required: at most 128 bytes of printable ASCII without spaces"
	case strings.TrimSpace(start.Prompt) == "":
		return "prompt is required"
	case start.Skill != "" && len(start.Skills) > 0:
		return "select skill or skills, not both"
	case start.ExpectedRunID != "" && (start.ConversationID == "" || !validRequestID(start.ExpectedRunID)):
		return "expected_run_id requires an exact conversation_id and a run ID"
	case start.TimeoutMS < 0:
		return "timeout_ms must not be negative"
	case start.TimeoutMS > (time.Duration(1<<63 - 1)).Milliseconds():
		return "timeout_ms is too large"
	case h.opts.MaxTimeout > 0 && start.TimeoutMS > h.opts.MaxTimeout.Milliseconds():
		return "timeout_ms is over the host's maximum of " + strconv.FormatInt(h.opts.MaxTimeout.Milliseconds(), 10)
	case start.Workspace != "" && !filepath.IsAbs(start.Workspace):
		return "workspace must be an absolute path"
	}
	return ""
}

// serves reports whether workspace, an absolute path, names the host's
// workspace. An in-memory host serves none.
func (h *Host) serves(workspace string) bool {
	if h.info.Workspace == "" {
		return false
	}
	resolved, err := filepath.EvalSymlinks(workspace)
	return err == nil && resolved == h.info.Workspace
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
	r, ref := h.find(req.Context(), req.PathValue("id"))
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	h.writeJSON(w, http.StatusOK, r.snapshotFor(req.Context()))
}

// owned returns the run named by req that this host can stream or cancel,
// or writes the refusal.
func (h *Host) owned(w http.ResponseWriter, req *http.Request) *run {
	r, ref := h.find(req.Context(), req.PathValue("id"))
	if ref == nil && r.snapshot().NotOwned {
		ref = refusedNotOwner
	}
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return nil
	}
	return r
}

// handleSteer records steering for a live run of a durable host's
// workspace through the runtime, which delivers it before the run's next
// model request. The message is never echoed or logged.
func (h *Host) handleSteer(w http.ResponseWriter, req *http.Request) {
	var body wire.SteerRequest
	if msg := decodeBody(w, req, &body, "steer request"); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	switch {
	case !validRequestID(body.RequestID):
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "request_id is required: at most 128 bytes of printable ASCII without spaces")
		return
	case strings.TrimSpace(body.Message) == "":
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "message is required")
		return
	}
	id := req.PathValue("id")
	// On a durable host the runtime decides whether the run takes
	// steering, so a resend of steering already recorded is reported as
	// such even after the run ended.
	_, ref := h.find(req.Context(), id)
	if ref == nil && h.opts.Runtime == nil {
		ref = refusedInMemorySteer
	}
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	var (
		receipt runtime.SteerReceipt
		err     error
	)
	ctx := scopeCommand(req.Context(), req)
	if !h.accept(w, req, func() { receipt, err = h.opts.Runtime.Steer(ctx, id, body.Message, body.RequestID) }) {
		return
	}
	if err != nil {
		ref = refusedSteer(err)
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	h.writeJSON(w, http.StatusOK, wire.SteerResponse{SteeringID: receipt.ID, Duplicate: receipt.Duplicate, State: receipt.State})
}

func (h *Host) handleCancel(w http.ResponseWriter, req *http.Request) {
	r := h.owned(w, req)
	if r == nil {
		return
	}
	if !h.accept(w, req, func() {
		if r.stop() {
			r.cancel()
		}
	}) {
		return
	}
	h.notifyList()
	h.writeJSON(w, http.StatusOK, r.snapshotFor(req.Context()))
}

// handleEvents streams a run's frames. The observer pulls from the run's
// log at its own pace; when it falls outside the retained window it gets a
// snapshot instead, so it never holds back the run or another observer.
func (h *Host) handleEvents(w http.ResponseWriter, req *http.Request) {
	ctx := req.Context()
	defer func() {
		if errors.Is(context.Cause(ctx), remote.ErrRevoked) {
			// A normal return would let net/http flush buffered frames.
			panic(http.ErrAbortHandler)
		}
	}()
	if ctx.Err() != nil {
		return
	}
	var pos uint64
	hasPos := req.URL.Query().Has("after")
	if hasPos {
		var err error
		if pos, err = strconv.ParseUint(req.URL.Query().Get("after"), 10, 64); err != nil {
			h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "after must be a cursor: a non-negative base-10 integer")
			return
		}
	}
	r := h.owned(w, req)
	if r == nil || ctx.Err() != nil {
		return
	}

	rc := http.NewResponseController(w)
	defer func() { _ = rc.SetWriteDeadline(time.Time{}) }() // best effort: the connection may be reused
	w.Header().Set("Content-Type", wire.ContentStream)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if h.flush(ctx, rc) != nil {
		return
	}
	h.streamEvents(ctx, rc, json.NewEncoder(w), r, pos, hasPos)
}

func (h *Host) streamEvents(ctx context.Context, rc *http.ResponseController, enc *json.Encoder, r *run, pos uint64, hasPos bool) {
	_, paired := remote.PrincipalFrom(ctx)
	for ctx.Err() == nil {
		r.mu.Lock()
		frames, end := r.log.next(pos, hasPos, frameBatch)
		changed := r.changed
		r.mu.Unlock()
		if paired {
			publicFrames(frames)
		}
		if len(frames) == 0 {
			select {
			case <-changed:
				continue
			case <-ctx.Done():
				return
			}
		}
		for i := range frames {
			if rc.SetWriteDeadline(time.Now().Add(h.opts.WriteTimeout)) != nil || ctx.Err() != nil || enc.Encode(&frames[i]) != nil {
				return
			}
		}
		if h.flush(ctx, rc) != nil || end {
			return
		}
		pos, hasPos = frames[len(frames)-1].Cursor, true
	}
}

func (h *Host) flush(ctx context.Context, rc *http.ResponseController) error {
	if err := rc.SetWriteDeadline(time.Now().Add(h.opts.WriteTimeout)); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return rc.Flush()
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

func (h *Host) writeStartRefusal(w http.ResponseWriter, ref *refusal, isRemote bool) {
	code := ref.code
	if !isRemote && ref.localCode != "" {
		code = ref.localCode
	}
	h.writeError(w, ref.status, code, ref.startMessage(isRemote))
}

func (t agentTarget) submission(start wire.StartRequest) (string, [sha256.Size]byte) {
	key, sum := start.RequestID, requestSum(start)
	if t.mainChat() != "" {
		key = runtime.AssistantChatRequestPrefix + key
		named := start
		named.ConversationID = t.assistant // the ID names its assistant
		if t.files != nil {
			named.Attachments = t.files.ids
		}
		sum = requestSum(named)
	}
	if t.projectChat {
		key = runtime.ProjectAgentChatRequestPrefix + key
		named := start
		named.ConversationID = t.assistant
		named.ExpectedRunID = t.project
		sum = requestSum(named)
	} else if t.project != "" {
		key = runtime.AgentTurnRequestPrefix + key
		// An agent turn ID names its target, not a revision of its instructions.
		sum = requestSum(wire.StartRequest{ConversationID: start.ConversationID, Prompt: t.project, Model: t.assistant})
	}

	return key, sum
}
