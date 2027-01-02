package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

type CatalogModel = inference.CatalogModel

type CatalogFailure = inference.CatalogFailure

type CatalogDefault struct {
	Upstream string `json:"upstream,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

type ModelCatalog struct {
	Version   int              `json:"version"`
	Upstreams []string         `json:"upstreams"`
	Models    []CatalogModel   `json:"models"`
	Default   *CatalogDefault  `json:"default,omitempty"`
	Failures  []CatalogFailure `json:"failures"`
	Error     string           `json:"error,omitempty"`
}

func (rt *Runtime) ModelCatalog(ctx context.Context) ModelCatalog {
	out := ModelCatalog{Version: 1, Upstreams: []string{}, Models: []CatalogModel{}, Failures: []CatalogFailure{}}
	eff, err := rt.loadSettings(inference.Config{})
	if err != nil {
		out.Error = err.Error()
		return out
	}
	cfg, err := rt.somaConfig(eff)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	groups, reason := inference.Discover(ctx, cfg)
	out.Error = reason
	for _, group := range groups {
		out.Upstreams = append(out.Upstreams, group.Upstream)
		if group.Message != "" {
			out.Failures = append(out.Failures, group.CatalogFailure)
		}
		out.Models = append(out.Models, group.Models...)
	}
	if reason == "" {
		if p, ok := inference.ReadPreferences(ctx, cfg); ok {
			if resolved, err := rt.resolveSettings(inference.Config{}, &config.Account{Upstream: p.Upstream, Model: p.Model, Effort: p.Effort}); err == nil {
				eff = resolved
			}
		}
		if eff.Model.Value != "" {
			effort := eff.Effort.Value
			if effort == config.EffortDefault {
				effort = ""
			}
			out.Default = &CatalogDefault{Upstream: eff.Upstream.Value, Model: eff.Model.Value, Effort: effort}
		}
	}
	return out
}
