package client

import (
	"context"
	"net/http"
)

type (
	// ModelCatalog is what the host's model provider offers now. It is for
	// selection only: a start can still be refused.
	ModelCatalog struct {
		Upstreams []string `json:"upstreams"`
		Models    []Model  `json:"models"`
		// Failures are the upstreams whose models could not be listed.
		Failures []ModelFailure `json:"failures"`
		// Error is why nothing could be listed, such as a missing connection.
		Error string `json:"error,omitempty"`
	}
	// Model is a choice for StartRequest's Upstream, Model and Effort.
	Model struct {
		Upstream string   `json:"upstream"`
		ID       string   `json:"id"`
		Efforts  []string `json:"efforts"` // empty when none can be chosen
	}
	// ModelFailure is one upstream that did not answer usably.
	ModelFailure struct {
		Upstream string `json:"upstream"`
		Message  string `json:"message"`
	}
)

// Models asks the host's provider for its models. It starts no run. A provider
// failure is reported in the catalog, not as an error.
func (c *Client) Models(ctx context.Context) (ModelCatalog, error) {
	var view struct {
		Version int `json:"version"`
		ModelCatalog
	}
	if err := c.t.Call(ctx, http.MethodGet, "/v1/models", nil, &view); err != nil {
		return ModelCatalog{}, err
	}
	return view.ModelCatalog, checkVersion(view.Version)
}
