package inference

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
)

var discoverModelsSpec = spec(discoverModelsName, "Read the Soma catalog visible to this conversation. Returns exact upstream/model pairs for start_work or delegate, their supported explicit efforts, and the account default when selectable. An effort of default requests the upstream's own default instead of inheriting an effort. Discovery does not start work or change settings.")

// A page stays below the tool result cap even with maximally escaped IDs.
const discoveryPageSize = 16

type modelChoice struct {
	Upstream string   `json:"upstream"`
	Model    string   `json:"model"`
	Efforts  []string `json:"efforts"`
}

type modelDefault struct {
	Upstream string `json:"upstream"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
}

type discoveryPage struct {
	Models               []modelChoice `json:"models"`
	AccountDefault       *modelDefault `json:"account_default,omitempty"`
	UnavailableUpstreams int           `json:"unavailable_upstreams,omitempty"`
	NextOffset           int64         `json:"next_offset,omitempty"`
}

func withModelDiscovery(tools toolset, call toolHandler, cfg Config) (toolset, toolHandler) {
	if call == nil {
		return tools, call
	}
	return extend(tools, discoverModelsSpec), func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		if name != discoverModelsName {
			return call(ctx, name, args)
		}
		var input struct{ Offset int64 }
		if err := json.Unmarshal(args, &input); err != nil {
			return "", err
		}
		page, err := discoverModelPage(ctx, cfg, input.Offset)
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(page)
		return string(b), err
	}
}

func discoverModelPage(ctx context.Context, cfg Config, offset int64) (discoveryPage, error) {
	groups, reason := Discover(ctx, cfg)
	if reason != "" {
		return discoveryPage{}, errors.New("model catalog unavailable: " + reason)
	}
	out := discoveryPage{Models: []modelChoice{}}
	var models []CatalogModel
	for _, group := range groups {
		if group.Message != "" {
			out.UnavailableUpstreams++
			continue
		}
		for _, m := range group.Models {
			if len(m.Upstream) <= sessionTargetMaxBytes && len(m.ID) <= sessionTargetMaxBytes {
				models = append(models, m)
			}
		}
	}
	if len(models) == 0 {
		if out.UnavailableUpstreams > 0 {
			return discoveryPage{}, errors.New("model catalog incomplete: no selectable models were returned and some upstreams were unavailable")
		}
		return out, nil
	}
	out.AccountDefault = selectableAccountDefault(ctx, cfg, models)
	start := min(offset, int64(len(models)))
	end := min(start+discoveryPageSize, int64(len(models)))
	for _, m := range models[start:end] {
		out.Models = append(out.Models, modelChoice{Upstream: m.Upstream, Model: m.ID, Efforts: m.Efforts})
	}
	if end < int64(len(models)) {
		out.NextOffset = end
	}
	return out, nil
}

func selectableAccountDefault(ctx context.Context, cfg Config, models []CatalogModel) *modelDefault {
	p, ok := ReadPreferences(ctx, cfg)
	if !ok {
		return nil
	}
	for _, m := range models {
		if m.Upstream == p.Upstream && m.ID == p.Model {
			d := &modelDefault{Upstream: m.Upstream, Model: m.ID}
			if slices.Contains(m.Efforts, p.Effort) {
				d.Effort = p.Effort
			}
			return d
		}
	}
	return nil
}
