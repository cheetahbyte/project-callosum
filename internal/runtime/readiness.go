package runtime

import (
	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

type ReadinessView struct {
	Version    int      `json:"version"`
	Configured bool     `json:"configured"`
	Missing    []string `json:"missing"`
	Model      string   `json:"model"`
	Upstream   string   `json:"upstream"`
}

func (rt *Runtime) ReadReadiness() ReadinessView {
	view := ReadinessView{Version: ReadVersion, Missing: []string{}}
	eff, err := rt.loadSettings(inference.Config{})
	if err != nil {
		return view
	}
	if eff.Endpoint.Value == "" {
		view.Missing = append(view.Missing, config.EnvEndpoint)
	}
	if !eff.TokenSet {
		view.Missing = append(view.Missing, config.EnvToken)
	}
	if eff.Upstream.Value == "" {
		view.Missing = append(view.Missing, config.EnvUpstream)
	}
	if eff.Model.Value == "" {
		view.Missing = append(view.Missing, config.EnvModel)
	}
	view.Model, view.Upstream = eff.Model.Value, eff.Upstream.Value
	if len(view.Missing) == 0 {
		cfg, err := rt.somaConfig(eff)
		view.Configured = err == nil && inference.ValidateTarget(cfg) == nil
	}
	return view
}
