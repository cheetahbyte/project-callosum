package hosted

import (
	"context"
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

var refusedAssistant = &refusal{status: http.StatusNotFound, code: wire.CodeUnknownAssistant, message: "no active assistant has that ID"}

// assistantRoutes serves assistants' main chats to socket and paired clients.
func (h *Host) assistantRoutes(mux *http.ServeMux) {
	durable := func(handle http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			if h.opts.Runtime == nil {
				h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "assistants need a durable host")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			handle(w, req)
		}
	}
	mux.HandleFunc("GET /v1/assistants", durable(h.handleAssistants))
	mux.HandleFunc("GET /v1/threads", durable(h.handleThreads))
	mux.HandleFunc("GET /v1/threads/{id}", durable(h.handleThread))
	mux.HandleFunc("GET /v1/threads/{id}/runs/{run}/files/{index}", durable(h.handleReplyFile))
	mux.HandleFunc("GET /v1/questions", durable(h.handleQuestions))
	mux.HandleFunc("POST /v1/questions/{id}/answer", durable(h.handleAnswer))
	mux.HandleFunc("GET /v1/skills", durable(h.handleSkills))
	mux.HandleFunc("GET /v1/assistants/{id}/work/{run}", durable(h.handleAssistantWork))
	mux.HandleFunc("GET /v1/assistants/{id}/chat", durable(h.handleAssistantChat))
	mux.HandleFunc("GET /v1/assistants/{id}/chat/{run}/attachments/{index}", durable(h.handleAssistantAttachment))
	mux.HandleFunc("GET /v1/assistants/{id}/runs/{run}/screenshots", durable(h.handleScreenshots))
	mux.HandleFunc("GET /v1/assistants/{id}/runs/{run}/screenshots/{operation}", durable(h.handleScreenshot))
	mux.HandleFunc("POST /v1/assistants/{id}/chat", durable(h.handleAssistantSend))
	mux.HandleFunc("POST /v1/assistants/{id}/stop", durable(h.handleAssistantStop))
	mux.HandleFunc("POST /v1/assistants/manage", durable(h.handleManage))
}

func (h *Host) handleAssistants(w http.ResponseWriter, req *http.Request) {
	view, err := h.opts.Runtime.ReadAssistants(req.Context())
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not read its assistants")
		return
	}
	h.writeJSON(w, http.StatusOK, view)
}

func (h *Host) handleAssistantChat(w http.ResponseWriter, req *http.Request) {
	view, ref := h.readAssistantChat(req.Context(), req.PathValue("id"))
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	hidePaths(req, view)
	h.writeJSON(w, http.StatusOK, view)
}

func (h *Host) readAssistantChat(ctx context.Context, assistant string) (runtime.ConversationView, *refusal) {
	view, err := h.opts.Runtime.ReadAssistantChat(ctx, assistant)
	switch {
	case errors.Is(err, runtime.ErrAssistantNotFound), errors.Is(err, runtime.ErrAssistantArchived):
		return view, refusedAssistant
	case err != nil:
		return view, &refusal{status: http.StatusInternalServerError, code: wire.CodeInternal, message: "the host could not read the assistant's chat"}
	}
	return view, nil
}

func (h *Host) handleAssistantSend(w http.ResponseWriter, req *http.Request) {
	var input wire.AssistantChatRequest
	target := agentTarget{assistant: req.PathValue("id")}
	var msg string
	if boundary, ok := isUpload(req); ok {
		files, ref := h.receive(w, req, boundary, &input)
		if ref != nil {
			h.writeError(w, ref.status, ref.code, ref.message)
			return
		}
		defer files.discard()
		target.files = files
	} else {
		msg = decodeBody(w, req, &input, "assistant chat request")
	}
	target.questions = input.Questions
	start := wire.StartRequest{
		RequestID: input.RequestID, Prompt: input.Prompt,
		Upstream: input.Upstream, Model: input.Model, Effort: input.Effort, Skill: input.Skill, TimeoutMS: input.TimeoutMS,
	}
	if msg == "" {
		msg = h.validateStart(start)
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	if r := h.start(w, req, start, target); r != nil && target.files != nil {
		<-r.ready // the turn has read the files, even if the client left
	}
}

// handleAssistantStop cancels the main chat's current turn. A host run
// outlives its turn while project work the turn started goes on, so the
// work history decides whether the turn itself is still working.
func (h *Host) handleAssistantStop(w http.ResponseWriter, req *http.Request) {
	assistant := req.PathValue("id")
	// Collected before reading history: a turn accepted in between is
	// still among the starting ones.
	starting, started := h.chatTurns(assistant)
	view, ref := h.readAssistantChat(req.Context(), assistant)
	if ref != nil {
		h.writeError(w, ref.status, ref.code, ref.message)
		return
	}
	turns := starting
	if n := len(view.Turns); n > 0 && view.Turns[n-1].Outcome == runtime.OutcomeUnfinished {
		live := view.Turns[n-1].RunID
		if r := started[live]; r != nil {
			turns = append(turns, r)
		} else if len(starting) == 0 {
			// Recovers a dead turn; one live in another process is refused.
			if r, ref := h.find(req.Context(), live); ref != nil || r.snapshot().NotOwned {
				if ref == nil {
					ref = refusedNotOwner
				}
				h.writeError(w, ref.status, ref.code, ref.message)
				return
			}
		}
	}
	if !h.accept(w, req, func() {
		for _, r := range turns {
			r.stop()
			r.cancel()
		}
	}) {
		return
	}
	h.notifyList()
	stopped := []wire.Snapshot{}
	for _, r := range turns {
		select {
		case <-r.ready:
		case <-req.Context().Done():
			return // the client left; the cancellation stands
		}
		if s := r.snapshot(); s.RunID != "" {
			stopped = append(stopped, s)
		}
	}
	h.writeJSON(w, http.StatusOK, wire.RunsResponse{Runs: stopped})
}

// chatTurns returns the runs this host holds for the assistant's main chat
// that have not ended: those not started yet, and the started ones by ID.
func (h *Host) chatTurns(assistant string) (starting []*run, started map[string]*run) {
	h.mu.Lock()
	defer h.mu.Unlock()
	started = map[string]*run{}
	for _, r := range h.requests {
		if r.assistant != assistant {
			continue
		}
		r.mu.Lock()
		switch {
		case !r.started:
			starting = append(starting, r)
		case r.log.status != wire.StatusEnded:
			started[r.log.runID] = r
		}
		r.mu.Unlock()
	}
	return starting, started
}

// projectSession logs project work the run's chat turn started or settled.
func (r *run) projectSession(ev runtime.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.started || r.finished {
		return
	}
	r.log.append(wire.Event{Kind: wire.EventProjectSession, ProjectSession: &wire.ProjectSession{
		SourceRunID: ev.RunID, RunID: ev.Accepted.RunID, ConversationID: ev.Accepted.ConversationID,
		Project: ev.Project, Outcome: string(ev.SessionOutcome),
	}})
	r.notifyLocked()
}
