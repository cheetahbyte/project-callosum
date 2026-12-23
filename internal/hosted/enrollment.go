package hosted

import (
	"net"
	"net/http"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/remote"
)

// handleInviteClient creates an invitation in the registry that serves the
// network listener, so the device redeems it from this same process.
func (h *Host) handleInviteClient(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store") // the response carries a secret
	name, ok := h.decodeClientName(w, req)
	if !ok {
		return
	}
	address := h.RemoteAddr()
	if tcp, ok := h.access.listener.Addr().(*net.TCPAddr); ok && tcp.IP.IsUnspecified() {
		h.writeError(w, http.StatusConflict, wire.CodeInvalidRequest,
			"an invitation needs an address the device can reach; serve on a specific address instead of "+address)
		return
	}
	expires := time.Now().Add(remote.InvitationLifetime).UTC()
	secret, err := h.access.registry.Invite(name)
	if err != nil {
		h.refuseNewClient(w, err)
		return
	}
	invitation := remote.Invitation{Address: address, Fingerprint: h.access.fingerprint, Secret: secret}
	if h.soma != nil {
		// Pairing must work even when Soma key custody fails. Without a
		// commitment the client falls back to Connect Soma.
		if key, err := h.soma.Commitment(req.Context()); err == nil {
			invitation.SomaKey = key
		}
	}
	h.writeJSON(w, http.StatusCreated, wire.InvitationResponse{Invitation: invitation.Encode(), ExpiresAt: expires})
}
