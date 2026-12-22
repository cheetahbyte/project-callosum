package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/config"
	"github.com/cheetahbyte/project-callosum/internal/inference"
)

// ProviderUsage is the versioned snapshot of fresh, reported provider windows.
// A lookup failure has no windows and carries a safe diagnostic in Error.
type ProviderUsage struct {
	Version int                     `json:"version"`
	Windows []inference.UsageWindow `json:"windows"`
	Error   string                  `json:"error,omitempty"`
}

// ProviderUsage reads limits with this runtime's Soma settings, without
// starting a turn, opening history, or requiring an upstream or model.
func (rt *Runtime) ProviderUsage(ctx context.Context) ProviderUsage {
	out := ProviderUsage{Version: 1, Windows: []inference.UsageWindow{}}
	eff, err := rt.loadSettings(inference.Config{})
	if err != nil {
		out.Error = "could not read provider usage settings"
		return out
	}
	var token string
	if rt.opt.Environment != nil {
		token = rt.opt.Environment(config.EnvToken)
	}
	windows, reason := inference.ReadUsage(ctx, eff.Inference(token))
	if reason != "" {
		out.Error = reason
		return out
	}
	out.Windows = windows
	return out
}
