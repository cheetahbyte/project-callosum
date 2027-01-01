package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cheetahbyte/axon/internal/terminalapi"
	"github.com/cheetahbyte/axon/internal/tui"
)

func (a *attachUI) hostedModelCommand(args string) {
	switch strings.TrimSpace(args) {
	case "":
		a.openModelPicker()
	case "refresh":
		a.loadModelCatalog(true)
	default:
		a.notice(tui.StyleError, "Usage: /model [refresh]")
	}
}

func (a *attachUI) loadModelCatalog(refresh bool) {
	models, ok := a.client.(modelControls)
	if !ok {
		if refresh {
			a.unsupported("/model")
		}
		return
	}
	if a.modelCatalogBusy {
		a.notice(tui.StyleDim, "A model catalog update is already in progress.")
		return
	}
	a.modelCatalogBusy = true
	if refresh {
		a.notice(tui.StyleDim, "Refreshing models…")
	}
	a.doRPC(func(ctx context.Context) (func(), error) {
		var catalog terminalapi.ModelCatalog
		var err error
		if admin, ok := a.client.(modelRefreshControls); refresh && ok {
			// Soma can wait up to five minutes for a confirmed restart.
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute+15*time.Second)
			defer cancel()
			err = admin.RefreshModels(ctx)
		}
		if err == nil {
			catalog, err = models.ModelCatalog(ctx)
		}
		return func() {
			a.modelCatalogBusy = false
			if err != nil {
				a.notice(tui.StyleError, "Model catalog unavailable: "+err.Error())
			} else {
				a.applyModelCatalog(catalog)
				if refresh {
					a.notice(tui.StyleDim, fmt.Sprintf("Model catalog refreshed (%d models).", len(catalog.Models)))
				}
			}
			a.drawPrompt()
			a.drawStatus()
		}, nil
	})
}

func (a *attachUI) applyModelCatalog(catalog terminalapi.ModelCatalog) {
	a.modelCatalogReady = true
	a.models, a.modelDetails, a.scopedModels = catalog.Models, catalog.Details, catalog.Scoped
	a.dupIDs = sharedModelIDs(a.models)
	a.state.Levels = catalog.Details[a.state.Model].Levels
}

func (a *attachUI) modelCatalogAvailable() bool {
	switch {
	case a.modelCatalogBusy:
		a.notice(tui.StyleDim, "A model catalog update is in progress.")
	case !a.modelCatalogReady:
		a.notice(tui.StyleDim, "Model catalog unavailable. Run /model refresh to retry.")
	default:
		return true
	}
	return false
}

func (a *attachUI) modelWindow(ref string) int { return a.modelDetails[ref].Window }

func (a *attachUI) availableScope() []string {
	var refs []string
	for _, ref := range a.scopedModels {
		if slices.Contains(a.models, ref) && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	return refs
}

func (a *attachUI) offeredModels() []string {
	if scope := a.availableScope(); len(scope) > 0 {
		return scope
	}
	return a.models
}

func (a *attachUI) hostedScoped() {
	if !a.modelCatalogAvailable() {
		return
	}
	refs := slices.Clone(a.models)
	for _, ref := range a.scopedModels {
		if !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		a.notice(tui.StyleDim, "No models available to scope.")
		return
	}
	items := modelItems(refs, a.state.Model, a.modelWindow)
	for i := range items {
		items[i].Mark = slices.Contains(a.scopedModels, items[i].Value)
	}
	p := tui.NewMultiPicker("Scoped models", items)
	p.SetPlaceholder("Filter models…")
	p.SelectValue(a.state.Model)
	a.picker = p
	a.pick = func(tui.Item) {
		var marked []string
		for _, item := range p.Marked() {
			marked = append(marked, item.Value)
		}
		models, ok := capability[scopedModelControls](a, "/scoped")
		if !ok {
			return
		}
		a.modelCatalogBusy = true
		a.doRPC(func(ctx context.Context) (func(), error) {
			scoped, err := models.SetScopedModels(ctx, marked)
			return func() {
				a.modelCatalogBusy = false
				if err != nil {
					a.notice(tui.StyleError, err.Error())
				} else {
					a.scopedModels = scoped
					switch len(scoped) {
					case 0:
						a.notice(tui.StyleDim, "No scoped models: Ctrl+P has nothing to switch between.")
					case 1:
						a.notice(tui.StyleDim, "Scoped to "+scoped[0]+".")
					default:
						a.notice(tui.StyleDim, fmt.Sprintf("Scoped to %d models. Ctrl+P switches between them.", len(scoped)))
					}
				}
				a.drawAll()
			}, nil
		})
	}
}

func (a *attachUI) changeModel(refs []string, announce bool) { //nolint:gocognit // cohesive function with ordered branches sharing local state; extracting helpers would add indirection without reducing logic
	if a.modelChanging || len(refs) == 0 {
		return
	}
	models, ok := capability[modelControls](a, "Switching models")
	if !ok {
		return
	}
	a.modelChanging = true
	a.doRPC(func(ctx context.Context) (func(), error) {
		var failures []string
		var chosen terminalapi.ModelResult
		for _, ref := range refs {
			res, err := models.SetModel(ctx, ref)
			if err == nil {
				chosen = res
				break
			}
			failures = append(failures, err.Error())
			if ctx.Err() != nil || terminalapi.NotDriver(err) {
				break
			}
		}
		return func() {
			a.modelChanging = false
			for _, failure := range failures {
				a.notice(tui.StyleError, failure)
			}
			if chosen.Model != "" {
				a.state.Model, a.state.Thinking, a.state.Levels = chosen.Model, chosen.Thinking, chosen.Levels
				if announce {
					a.notice(tui.StyleDim, fmt.Sprintf("Model %s, thinking %s.", tui.ModelLabel(chosen.Model), chosen.Thinking))
				}
			}
			a.drawAll()
		}, nil
	})
}

func (a *attachUI) changeEffort(level string, announce bool) {
	if a.modelChanging {
		return
	}
	thinking, ok := capability[thinkingControls](a, "Changing the thinking level")
	if !ok {
		return
	}
	a.modelChanging = true
	a.doRPC(func(ctx context.Context) (func(), error) {
		err := thinking.SetThinking(ctx, level)
		return func() {
			a.modelChanging = false
			if err != nil {
				a.notice(tui.StyleError, err.Error())
			} else {
				a.state.Thinking = level
				if announce {
					a.notice(tui.StyleDim, fmt.Sprintf("Thinking %s for %s.", level, tui.ModelLabel(a.state.Model)))
				}
			}
			a.drawAll()
		}, nil
	})
}
