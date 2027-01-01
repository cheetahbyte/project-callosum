package client

import (
	"context"
	"net/http"
)

type (
	ModelCatalog struct {
		Upstreams []string       `json:"upstreams"`
		Models    []Model        `json:"models"`
		Failures  []ModelFailure `json:"failures"`
		Error     string         `json:"error,omitempty"`
	}
	Model struct {
		Upstream string   `json:"upstream"`
		ID       string   `json:"id"`
		Efforts  []string `json:"efforts"`
		Window   int      `json:"context_window,omitempty"`
		Images   bool     `json:"image_input,omitempty"`
	}
	ModelFailure struct {
		Upstream string `json:"upstream"`
		Message  string `json:"message"`
	}
)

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
