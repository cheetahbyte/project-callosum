package hosted

import (
	"context"
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/inference"
	"github.com/cheetahbyte/project-callosum/internal/remote"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// somaRoutes lets socket and paired clients sign the runtime in to Soma and
// discover its models. No response carries the token.
func (h *Host) somaRoutes(mux *http.ServeMux) {
	durable := func(refusal string, handle http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			if h.opts.Runtime == nil {
				h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, refusal)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			handle(w, req)
		}
	}
	const refusal = "a Soma connection needs a durable host"
	mux.HandleFunc("GET /v1/models", durable("model discovery needs a durable host", func(w http.ResponseWriter, req *http.Request) {
		h.writeJSON(w, http.StatusOK, h.opts.Runtime.ModelCatalog(req.Context()))
	}))
	mux.HandleFunc("GET /v1/soma", durable(refusal, h.writeSoma))
	mux.HandleFunc("POST /v1/soma/sign-in", durable(refusal, h.handleSomaSignIn))
	mux.HandleFunc("POST /v1/soma/enroll", h.handleSomaEnroll)
	mux.HandleFunc("POST /v1/soma/sign-in/cancel", durable(refusal, h.handleSomaCancel))
	mux.HandleFunc("POST /v1/soma/model", durable(refusal, h.handleSomaModel))
	mux.HandleFunc("POST /v1/soma/disconnect", durable(refusal, h.handleSomaDisconnect))
}

func (h *Host) writeSoma(w http.ResponseWriter, req *http.Request) {
	h.writeJSON(w, http.StatusOK, h.soma.Status(req.Context()))
}

func (h *Host) handleSomaSignIn(w http.ResponseWriter, req *http.Request) {
	var input wire.SomaSignInRequest
	if msg := decodeBody(w, req, &input, "Soma sign-in request"); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	owner := ""
	if p, ok := remote.PrincipalFrom(req.Context()); ok {
		owner = p.Name
	}
	var ready <-chan struct{}
	var err error
	// Accepted like a run: it goes on without this client, unless the
	// client's credential is revoked.
	if !h.accept(w, req, func() { ready, err = h.soma.SignIn(input.Endpoint, owner) }) {
		return
	}
	if err != nil {
		h.refuseSoma(w, err)
		return
	}
	select {
	case <-ready:
	case <-req.Context().Done():
		return
	}
	h.writeSoma(w, req)
}

func (h *Host) handleSomaEnroll(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store") // the start result carries an approval ID
	p, ok := remote.PrincipalFrom(req.Context())
	if !ok {
		h.writeError(w, http.StatusForbidden, wire.CodeSomaEnrollmentRequiresPairing, "a delegated Soma enrollment must be started by a paired client")
		return
	}
	var input wire.SomaEnrollRequest
	if msg := decodeBody(w, req, &input, "Soma enrollment request"); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	var wait func(context.Context) (runtime.SomaEnrollment, error)
	err := runtime.ErrSomaEnrollmentUnavailable
	// Admission only begins the attempt; waiting for Soma happens outside
	// it, so that a slow issuer never delays revoking a client.
	if !h.accept(w, req, func() {
		if h.soma != nil {
			wait, err = h.soma.StartEnroll(p.Name, input.CredentialExpiresAt)
		}
	}) {
		return
	}
	var result runtime.SomaEnrollment
	if err == nil {
		result, err = wait(req.Context())
	}
	switch {
	case errors.Is(err, runtime.ErrSomaEnrollmentUnavailable):
		h.writeError(w, http.StatusConflict, wire.CodeSomaEnrollmentUnavailable, runtime.ErrSomaEnrollmentUnavailable.Error())
	case err != nil:
		h.refuseSoma(w, err)
	default:
		h.writeJSON(w, http.StatusOK, result)
	}
}

func (h *Host) handleSomaCancel(w http.ResponseWriter, req *http.Request) {
	var input wire.SomaCancelRequest
	msg := decodeBody(w, req, &input, "Soma cancel request")
	if msg == "" && input.ID == "" {
		msg = "id is required"
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	if h.accept(w, req, func() { h.soma.Cancel(input.ID) }) {
		h.writeSoma(w, req)
	}
}

func (h *Host) handleSomaModel(w http.ResponseWriter, req *http.Request) {
	var input wire.SomaModelRequest
	msg := decodeBody(w, req, &input, "Soma model request")
	if msg == "" && input != (wire.SomaModelRequest{}) && (input.Upstream == "" || input.Model == "") {
		msg = "upstream and model are required together"
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	save, err := h.soma.ChooseModel(req.Context(), input.Upstream, input.Model, input.Effort)
	if err == nil && !h.accept(w, req, func() { err = save() }) {
		return
	}
	if err != nil {
		h.refuseSoma(w, err)
		return
	}
	h.writeSoma(w, req)
}

func (h *Host) handleSomaDisconnect(w http.ResponseWriter, req *http.Request) {
	var revoke func(context.Context) string
	var err error
	if !h.accept(w, req, func() { revoke, err = h.soma.Disconnect() }) {
		return
	}
	if err != nil {
		h.refuseSoma(w, err)
		return
	}
	message := revoke(req.Context())
	status := h.soma.Status(req.Context())
	if message != "" {
		status.Message = message
	}
	h.writeJSON(w, http.StatusOK, status)
}

func (h *Host) refuseSoma(w http.ResponseWriter, err error) {
	if ie, ok := errors.AsType[*inference.InputError](err); ok {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, ie.Message)
		return
	}
	h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "the host could not change its Soma connection")
}
