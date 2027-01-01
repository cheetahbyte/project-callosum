package runtime

import (
	"context"

	"github.com/cheetahbyte/project-callosum/internal/inference"
)

type ProviderUsage struct {
	Version int                     `json:"version"`
	Windows []inference.UsageWindow `json:"windows"`
	Error   string                  `json:"error,omitempty"`
}

func (rt *Runtime) ProviderUsage(ctx context.Context) ProviderUsage {
	out := ProviderUsage{Version: 1, Windows: []inference.UsageWindow{}}
	eff, err := rt.loadSettings(inference.Config{})
	if err != nil {
		out.Error = "could not read provider usage settings"
		return out
	}
	cfg, err := rt.somaConfig(eff)
	if err != nil {
		out.Error = "could not read provider usage settings"
		return out
	}
	windows, reason := inference.ReadUsage(ctx, cfg)
	if reason != "" {
		out.Error = reason
		return out
	}
	out.Windows = windows
	return out
}
