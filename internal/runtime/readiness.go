package runtime

import (
	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// ReadinessView reports the offline configuration of a new Execution.
type ReadinessView struct {
	Version    int      `json:"version"`
	Configured bool     `json:"configured"`
	Missing    []string `json:"missing"`
	Model      string   `json:"model"`
	Upstream   string   `json:"upstream"`
}

// ReadReadiness checks the default model settings for a new Execution
// without opening history or contacting Soma. Missing lists unset fields,
// not invalid ones. If settings cannot be resolved, Configured is false
// and the target and missing fields are unknown.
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
		// Like a run, validate the original token, not its trimmed presence check.
		token := rt.opt.Environment(config.EnvToken)
		view.Configured = inference.ValidateTarget(eff.Inference(token)) == nil
	}
	return view
}
