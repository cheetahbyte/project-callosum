package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/cheetahbyte/axon/internal/config"
)

// ModelCatalog returns the runtime's current model catalog.
func (c *Client) ModelCatalog(ctx context.Context) (ModelCatalog, error) {
	return c.modelCatalog(ctx, "models", nil)
}

// SetScopedModels replaces the scoped model selection and returns the updated catalog.
func (c *Client) SetScopedModels(ctx context.Context, marked []string) (ModelCatalog, error) {
	return c.modelCatalog(ctx, "set_scoped_models", struct {
		Models []string `json:"models"`
	}{nonnilStrings(marked)})
}

func (c *Client) modelCatalog(ctx context.Context, method string, params interface{}) (ModelCatalog, error) {
	_, raw, err := c.call(ctx, method, params)
	if err != nil {
		return ModelCatalog{}, err
	}
	var res ModelCatalog
	err = json.Unmarshal(raw, &res)
	return res, err
}

// RefreshModels asks the runtime to refresh its model catalog.
func (c *Client) RefreshModels(ctx context.Context) error {
	_, _, err := c.call(ctx, "refresh_models", nil)
	return err
}

func (d *driver) modelCatalog() (ModelCatalog, *protocolError) {
	// Refresh publishes atomically; use a single snapshot for names and metadata.
	cfg := d.sess.ModelConfig()
	all := cfg.ModelRefs()
	scoped := d.sess.Config.Settings.EnabledModels
	names := make([]string, 0, len(all))
	for _, ref := range scoped {
		if slices.Contains(all, ref) && !slices.Contains(names, ref) {
			names = append(names, ref)
		}
	}
	for _, ref := range all {
		if !slices.Contains(names, ref) {
			names = append(names, ref)
		}
	}
	details := make(map[string]ModelDetail, len(names))
	for _, ref := range names {
		_, m, err := cfg.Model(ref)
		if err != nil {
			return ModelCatalog{}, problem("operation_failed", err.Error())
		}
		details[ref] = ModelDetail{Levels: m.Levels(), Images: slices.Contains(m.Input, "image"), Window: m.ContextWindow}
	}
	return ModelCatalog{Models: names, Details: details, Scoped: scoped}, nil
}

func (d *driver) setScopedModels(raw json.RawMessage) (ModelCatalog, *protocolError) {
	if !d.multi || d.sess.Config.Root == "" {
		return ModelCatalog{}, invalidParams("Scoped models require a local session host.")
	}
	var p struct {
		Models *[]string `json:"models"`
	}
	if err := params(raw, &p); err != nil {
		return ModelCatalog{}, err
	}
	if p.Models == nil {
		return ModelCatalog{}, invalidParams("A models array is required.")
	}
	s := d.sess
	enabled := s.Config.Settings.EnabledModels
	all := s.ModelConfig().ModelRefs()
	for _, ref := range *p.Models {
		if !slices.Contains(all, ref) && !slices.Contains(enabled, ref) {
			return ModelCatalog{}, invalidParams(fmt.Sprintf("Model %q is not in the catalog or already scoped.", ref))
		}
	}
	var next []string
	for _, ref := range enabled {
		if slices.Contains(*p.Models, ref) && !slices.Contains(next, ref) {
			next = append(next, ref)
		}
	}
	for _, ref := range *p.Models {
		if !slices.Contains(next, ref) {
			next = append(next, ref)
		}
	}
	if err := config.SetEnabledModels(s.Config.Root, next); err != nil {
		return ModelCatalog{}, problem("settings_not_saved", err.Error())
	}
	s.Config.Settings.EnabledModels = next
	return d.modelCatalog()
}

func (d *driver) refreshModels(r request) *protocolError {
	if err := params(r.Params, &struct{}{}); err != nil {
		return err
	}
	if !d.multi || d.sess.Config.Root == "" {
		return invalidParams("Model refresh requires a local session host.")
	}
	// Discovery can wait for Soma to restart. Do not block the hub dispatcher.
	c, s := d.current, d.sess
	go func() {
		err := s.RefreshModels()
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.ctx.Err() != nil {
			return
		}
		if err != nil {
			d.sendToLocked(c, replyError(r.ID, problem("operation_failed", err.Error())))
			return
		}
		d.sendToLocked(c, replyResult(r.ID, struct{}{}))
	}()
	return nil
}
