package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// CatalogModel identifies a target and its supported explicit efforts.
type CatalogModel = inference.CatalogModel

// CatalogFailure describes one upstream that could not be listed.
type CatalogFailure = inference.CatalogFailure

// ModelCatalog is a snapshot for selection, not an admission decision.
// Error describes a global failure. Failures apply to individual upstreams.
type ModelCatalog struct {
	Version   int              `json:"version"`
	Upstreams []string         `json:"upstreams"`
	Models    []CatalogModel   `json:"models"`
	Failures  []CatalogFailure `json:"failures"`
	Error     string           `json:"error,omitempty"`
}

// ModelCatalog contacts Soma on explicit request, without opening history
// or requiring an already configured upstream or model.
func (rt *Runtime) ModelCatalog(ctx context.Context) ModelCatalog {
	out := ModelCatalog{Version: 1, Upstreams: []string{}, Models: []CatalogModel{}, Failures: []CatalogFailure{}}
	eff, err := rt.loadSettings(inference.Config{})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	var token string
	if rt.opt.Environment != nil {
		token = rt.opt.Environment(config.EnvToken)
	}
	groups, reason := inference.Discover(ctx, eff.Inference(token))
	out.Error = reason
	for _, group := range groups {
		out.Upstreams = append(out.Upstreams, group.Upstream)
		if group.Message != "" {
			out.Failures = append(out.Failures, group.CatalogFailure)
		}
		out.Models = append(out.Models, group.Models...)
	}
	return out
}
