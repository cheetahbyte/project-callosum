package config

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// ExplicitSoma builds an offered-model snapshot without loading the process's
// connection or settings. Only the supplied storage root holds catalog data.
func ExplicitSoma(ctx context.Context, root, endpoint, token string, models []string, defaultModel, thinking string) (*Config, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("config.storage_dir must be an absolute path")
	}
	offered := make(map[string]bool, len(models))
	for _, ref := range models {
		name, id, ok := strings.Cut(ref, "/")
		if !ok || name == "" || id == "" || offered[ref] {
			return nil, errors.New("models must be distinct provider/model names")
		}
		offered[ref] = true
	}
	if !offered[defaultModel] || !slices.Contains(ThinkingLevels, thinking) {
		return nil, errors.New("config requires an offered default_model and a default_thinking level")
	}
	cfg, err := discover(ctx, root, connection{URL: endpoint, Token: token})
	if err != nil {
		return nil, err
	}
	for _, ref := range models {
		_, info, err := cfg.Model(ref)
		if err != nil {
			return nil, err
		}
		if ref == defaultModel && !slices.Contains(info.Levels(), thinking) {
			return nil, fmt.Errorf("default_thinking is unsupported by %q", ref)
		}
	}
	// EnabledModels alone only orders the picker. Restrict lookup as well.
	for name, pc := range cfg.Providers {
		pc.Models = slices.DeleteFunc(pc.Models, func(m ModelInfo) bool { return !offered[name+"/"+m.ID] })
		if len(pc.Models) == 0 {
			delete(cfg.Providers, name)
		} else {
			cfg.Providers[name] = pc
		}
	}
	cfg.Settings = Settings{DefaultModel: defaultModel, DefaultThinking: thinking, EnabledModels: slices.Clone(models), Search: "builtin"}
	return cfg, nil
}
