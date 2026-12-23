package inference

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

// preferencesTimeout is short: new work waits for the answer and can go on
// without it.
const preferencesTimeout = 3 * time.Second

// CatalogModel identifies a target and its supported explicit efforts.
type CatalogModel struct {
	Upstream string   `json:"upstream"`
	ID       string   `json:"id"`
	Efforts  []string `json:"efforts"`
}

// CatalogFailure describes one upstream that could not be listed.
type CatalogFailure struct {
	Upstream string `json:"upstream"`
	Message  string `json:"message"`
}

// CatalogGroup holds either models or a safe failure message for one upstream.
type CatalogGroup struct {
	CatalogFailure
	Models []CatalogModel
}

// Preferences are the defaults of a Soma account, each "" without one.
type Preferences struct {
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	Effort   string `json:"reasoningEffort"`
}

// ReadPreferences returns the preferences of the account the token of cfg
// belongs to. ok is false when Soma did not answer with usable ones, as
// versions without preferences do.
func ReadPreferences(ctx context.Context, cfg Config) (p Preferences, ok bool) {
	if ValidateConnection(cfg) != nil {
		return Preferences{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, preferencesTimeout)
	defer cancel()
	if reason := fetchCatalog(ctx, cfg, "/v1/preferences", &p); reason != "" {
		return Preferences{}, false
	}
	named := p.Upstream != "" || p.Model != ""
	if named && (!catalogName(p.Upstream, cfg.Token) || !catalogName(p.Model, cfg.Token)) || p.Effort != "" && !slices.Contains(Efforts, p.Effort) {
		return Preferences{}, false
	}
	return p, true
}

// Discover shares one deadline across the whole lookup. Keep results in
// upstream order regardless of which request finishes first.
func Discover(ctx context.Context, cfg Config) ([]CatalogGroup, string) {
	if err := ValidateConnection(cfg); err != nil {
		return nil, err.Error()
	}
	ctx, cancel := context.WithTimeout(ctx, effortCheckTimeout)
	defer cancel()
	var list wire.Upstreams
	if reason := fetchCatalog(ctx, cfg, "/v1/upstreams", &list); reason != "" {
		return nil, reason
	}
	if list.Upstreams == nil {
		return nil, "Soma returned an invalid upstream list"
	}
	if len(list.Upstreams) > 64 {
		return nil, "Soma returned too many upstreams"
	}
	slices.Sort(list.Upstreams)
	names := slices.Compact(list.Upstreams)
	for _, name := range names {
		if !catalogName(name, cfg.Token) {
			return nil, "Soma returned an invalid upstream name"
		}
	}
	groups := make([]CatalogGroup, len(names))
	var wg sync.WaitGroup
	for worker := range min(4, len(names)) {
		wg.Go(func() {
			for i := worker; i < len(names); i += 4 {
				target := cfg
				target.Upstream = names[i]
				groups[i] = discoverGroup(ctx, target)
			}
		})
	}
	wg.Wait()
	return groups, ""
}

func catalogName(name, token string) bool {
	return len(name) <= 512 && strings.TrimSpace(name) == name && checkName("name", name) == nil && name != token
}

func discoverGroup(ctx context.Context, cfg Config) CatalogGroup {
	g := CatalogGroup{CatalogFailure: CatalogFailure{Upstream: cfg.Upstream}}
	models, reason := catalog(ctx, cfg)
	if reason != "" {
		g.Message = reason
		return g
	}
	if models == nil {
		g.Message = "Soma returned an invalid model list"
		return g
	}
	if len(models) > 4096 {
		g.Message = "Soma returned too many models"
		return g
	}
	seen := make(map[string]bool)
	for _, m := range models {
		if !catalogName(m.ID, cfg.Token) {
			g.Models = nil
			g.Message = "Soma returned an invalid model name"
			return g
		}
		// Match CheckEffort, which uses the first entry for a model ID.
		if !seen[m.ID] {
			g.Models = append(g.Models, CatalogModel{Upstream: cfg.Upstream, ID: m.ID, Efforts: supportedEfforts(m)})
			seen[m.ID] = true
		}
	}
	return g
}
