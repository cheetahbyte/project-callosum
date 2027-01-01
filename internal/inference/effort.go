package inference

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cheetahbyte/soma/pkg/config"
	"github.com/cheetahbyte/soma/pkg/wire"
)

var Efforts = slices.Clone(config.ThinkingLevels)

const (
	effortCheckTimeout = 10 * time.Second

	maxCatalogBytes = 4 << 20

	credentialRejected = "Soma rejected the credential; check the Soma token or connect Soma again" //nolint:gosec // G101: a message about a credential, not one.
)

func CheckEffort(ctx context.Context, cfg Config) error {
	_, err := CheckModel(ctx, cfg)
	return err
}

func CheckModel(ctx context.Context, cfg Config) (int, error) {
	if err := ValidateTarget(cfg); err != nil {
		return 0, err
	}
	if cfg.Effort == "" {
		return 0, nil
	}
	models, reason := catalog(ctx, cfg)
	if reason != "" {
		return 0, effortError("support for reasoning effort %s could not be verified: %s", cfg.Effort, reason)
	}
	i := slices.IndexFunc(models, func(m config.ModelInfo) bool { return m.ID == cfg.Model })
	if i < 0 {
		return 0, effortError("support for reasoning effort %s could not be verified: Soma does not list model %q for upstream %q", cfg.Effort, cfg.Model, cfg.Upstream)
	}
	m := models[i]
	levels := supportedEfforts(m)
	if slices.Contains(levels, cfg.Effort) {
		return m.ContextWindow, nil
	}
	if !slices.Contains(m.Levels(), cfg.Effort) {
		if m.Reasoning != nil && !*m.Reasoning {
			return 0, effortError("model %q does not reason, so reasoning effort %s cannot apply; it supports only off", cfg.Model, cfg.Effort)
		}
		return 0, effortError("model %q does not support reasoning effort %s; it supports: %s", cfg.Model, cfg.Effort, strings.Join(levels, ", "))
	}
	return 0, effortError("Soma sends no reasoning effort to model %q for %s, so it would not apply", cfg.Model, cfg.Effort)
}

func supportedEfforts(m config.ModelInfo) []string {
	levels := []string{}
	for _, level := range Efforts {
		if slices.Contains(m.Levels(), level) {
			if _, sent := m.WireEffort(level); sent || level == "off" {
				levels = append(levels, level)
			}
		}
	}
	return levels
}

func effortError(format string, args ...any) error {
	return &InputError{Field: "effort", Message: fmt.Sprintf(format, args...)}
}

func catalog(ctx context.Context, cfg Config) (models []config.ModelInfo, reason string) {
	var info wire.Info
	reason = fetchCatalog(ctx, cfg, "/v1/info?upstream="+url.QueryEscape(cfg.Upstream), &info)
	return info.Models, reason
}

func fetchCatalog(ctx context.Context, cfg Config, path string, dest any) string {
	ctx, cancel := context.WithTimeout(ctx, effortCheckTimeout)
	defer cancel()
	target := strings.TrimRight(cfg.Endpoint, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "the Soma endpoint is not a usable URL"
	}
	setSomaHeaders(req, cfg)
	hc, err := httpClient(cfg)
	if err != nil {
		return "the registered Soma key is unavailable"
	}
	res, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "the catalog request was cancelled or timed out"
		}
		return "the connection to Soma failed"
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return credentialRejected
	case res.StatusCode == http.StatusNotFound && strings.HasPrefix(path, "/v1/info?"):
		return fmt.Sprintf("Soma has no model catalog for upstream %q (HTTP 404); check the endpoint and upstream", cfg.Upstream)
	case res.StatusCode != http.StatusOK:
		return fmt.Sprintf("Soma did not return the model catalog (HTTP %d)", res.StatusCode)
	case res.Header.Get(wire.HeaderProtocol) != strconv.Itoa(wire.Version):
		return "the endpoint did not answer as a compatible Soma server"
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxCatalogBytes+1))
	if ctx.Err() != nil {
		return "the catalog request was cancelled or timed out"
	}
	if err != nil || len(data) > maxCatalogBytes || json.Unmarshal(data, dest) != nil {
		return "Soma returned an unreadable model catalog"
	}
	return ""
}

func setSomaHeaders(req *http.Request, cfg Config) {
	if cfg.Identity == nil {
		req.Header.Set("Authorization", "Bearer "+cfg.Token)
	}
	req.Header.Set(wire.HeaderProtocol, strconv.Itoa(wire.Version))
}
