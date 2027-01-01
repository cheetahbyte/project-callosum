package hosted

import (
	"context"
	"errors"
	"net/http"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

func (h *Host) mcpRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/mcp/servers", h.terminal(h.handleConfiguredMCP))
	mux.HandleFunc("POST /v1/mcp/probe", h.terminal(h.handleProbeMCP))
}

func (h *Host) handleConfiguredMCP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		AxonHome string `json:"axon_home"`
	}
	if msg := decodeBody(w, r, &input, "MCP server request"); msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	view, err := h.opts.Runtime.ConfiguredMCP(r.Context(), input.AxonHome)
	h.terminalReply(w, view, err)
}

func (h *Host) handleProbeMCP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name     string `json:"name"`
		AxonHome string `json:"axon_home"`
	}
	msg := decodeBody(w, r, &input, "MCP probe request")
	if msg == "" && input.Name == "" {
		msg = "name is required"
	}
	if msg != "" {
		h.writeError(w, http.StatusBadRequest, wire.CodeInvalidRequest, msg)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), manageTestTimeout)
	defer cancel()
	defer context.AfterFunc(h.base, cancel)()
	view, err := h.opts.Runtime.ProbeMCP(ctx, input.Name, input.AxonHome)
	if h.base.Err() != nil && errors.Is(err, context.Canceled) {
		h.writeError(w, http.StatusServiceUnavailable, wire.CodeShuttingDown, "the host is shutting down")
		return
	}
	h.terminalReply(w, view, err)
}
