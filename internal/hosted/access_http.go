package hosted

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// socketAdmin is only mounted on the private Unix socket, never in the
// shared mux served over the network, even for an authenticated client.
func (h *Host) socketAdmin(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/clients", func(w http.ResponseWriter, _ *http.Request) {
		h.writeJSON(w, http.StatusOK, h.access.registry.List())
	})
	mux.HandleFunc("POST /v1/clients", h.handlePairClient)
	mux.HandleFunc("POST /v1/clients/invite", h.handleInviteClient)
	mux.HandleFunc("POST /v1/clients/revoke", h.handleRevokeClient)
}

func (h *Host) handlePairClient(w http.ResponseWriter, req *http.Request) {
	// This is the one response that carries the bearer token.
	w.Header().Set("Cache-Control", "no-store")
	name, ok := h.decodeClientName(w, req)
	if !ok {
		return
	}
	enrollment, err := h.access.registry.Pair(name)
	if err != nil {
		h.refuseNewClient(w, err)
		return
	}
	enrollment.Fingerprint = h.access.fingerprint
	h.writeJSON(w, http.StatusCreated, enrollment)
}

// refuseNewClient reports why a client name was not paired or invited.
func (h *Host) refuseNewClient(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, remote.ErrInvalidClientName):
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, remote.ErrInvalidClientName.Error())
	case errors.Is(err, remote.ErrClientNameUsed):
		h.writeError(w, http.StatusConflict, wire.CodeInvalidRequest, "the client name is already used")
	default:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "cannot store the new client credential")
	}
}

func (h *Host) handleRevokeClient(w http.ResponseWriter, req *http.Request) {
	name, ok := h.decodeClientName(w, req)
	if !ok {
		return
	}
	err := h.access.registry.Revoke(name)
	if err == nil && h.soma != nil {
		// The device can no longer choose whose Soma account this runtime uses.
		h.soma.CancelOwned(name)
	}
	switch {
	case errors.Is(err, remote.ErrUnknownClient):
		h.writeError(w, http.StatusNotFound, wire.CodeInvalidRequest, "no client is paired under that name")
	case err != nil:
		h.writeError(w, http.StatusInternalServerError, wire.CodeInternal, "cannot store the client revocation")
	default:
		h.writeJSON(w, http.StatusOK, struct{}{})
	}
}

func (h *Host) decodeClientName(w http.ResponseWriter, req *http.Request) (string, bool) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(bodyReadTimeout))
	defer func() { _ = rc.SetReadDeadline(time.Time{}) }()
	dec := json.NewDecoder(http.MaxBytesReader(w, req.Body, 1024))
	dec.DisallowUnknownFields()
	var body wire.ClientNameRequest
	if err := dec.Decode(&body); err != nil || body.Name == "" || !errors.Is(dec.Decode(new(any)), io.EOF) {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, "expected a JSON object with a client name")
		return "", false
	}
	return body.Name, true
}
