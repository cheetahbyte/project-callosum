package main

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a *app) chooseAssistantModel(c *chat, choice modelChoice) error {
	previous, ok := a.cfg.AssistantModels[c.key]
	a.cfg.AssistantModels[c.key] = choice
	if err := a.cfg.save(); err != nil {
		if ok {
			a.cfg.AssistantModels[c.key] = previous
		} else {
			delete(a.cfg.AssistantModels, c.key)
		}
		return err
	}
	c.choice.Set(choice)
	return nil
}

func (p *assistantEditor) modelView(a *app) {
	c := a.helpers[p.item.key()]
	if c == nil {
		assistantHint("This assistant is no longer available.")
		return
	}
	models := ui.NewSignal[*runtime.ModelCatalog](nil)
	loading := ui.NewSignal(false)
	query := ui.NewSignal("")
	load := func() {
		if loading.Peek() {
			return
		}
		loading.Set(true)
		source := a.link(c)
		go func() {
			catalog := a.catalogOf(source, source.workspace)
			a.ui.Post(func() { models.Set(&catalog); loading.Set(false) })
		}()
	}
	a.ui.Post(load)
	choose := func(choice modelChoice) {
		p.problem.Set("")
		if err := a.chooseAssistantModel(c, choice); err != nil {
			p.problem.Set("Could not save this model. " + err.Error())
		}
	}
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text("Chat model").Style(s.FontSize(15), s.FontWeight(s.Medium), s.Grow(1))
		ui.Show(loading, func() { ui.Spinner().Style(square(14)) })
		settingButton("Reload models", load).Disabled(loading)
	})
	assistantHint("Saved on this Mac for the next message in this assistant’s main chat. Changing providers can share previous messages with the new provider.")
	ui.Dynamic(func() {
		assistantEffortOptions(c, models.Get(), choose)
	})
	ui.TextInput(query).Placeholder("Search models or providers").Label("Search models").Style(styleField, s.Width(s.Fill), s.Height(32), s.FontSize(13))
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		assistantModelRow("Default model", "", func() bool { return c.choice.Get().Model == "" }, func() { choose(modelChoice{}) })
		ui.Dynamic(func() {
			assistantModelOptions(c, models.Get(), query.Get(), choose)
		})
	})
}

func assistantModelRow(label, provider string, selected func() bool, choose func()) {
	ui.ButtonBase().Label(label).Role(ui.RoleRadio).Checked(selected).Style(styleRow, s.When(selected, styleRowSelected)).OnClick(choose).Children(func() {
		ui.Text(label).Style(styleRowText)
		if provider != "" {
			assistantHint(provider)
		}
		ui.Show(selected, func() { iconView(iconCheck, colLink).Style(square(15)) })
	})
}

func assistantEffortOptions(c *chat, catalog *runtime.ModelCatalog, choose func(modelChoice)) {
	selected := c.choice.Get()
	if selected.Model == "" {
		return
	}
	ui.Text(modelName(selected.Model)+" · "+selected.Upstream).Style(s.FontWeight(s.Medium), s.FontSize(14))
	if catalog == nil {
		return
	}
	i := slices.IndexFunc(catalog.Models, func(m runtime.CatalogModel) bool { return m.ID == selected.Model && m.Upstream == selected.Upstream })
	if i < 0 {
		assistantHint("The saved model is missing from this catalog. Choose another or reset to the default.")
		return
	}
	efforts := catalog.Models[i].Efforts
	if len(efforts) == 0 && selected.Effort == "" {
		return
	}
	if selected.Effort != "" && !slices.Contains(efforts, selected.Effort) {
		assistantHint("The saved effort is unavailable. Choose a supported effort.")
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Wrap(true), s.Gap(4)).Children(func() {
		assistantHint("Reasoning effort")
		for _, level := range append([]string{""}, efforts...) {
			chosen := selected.Effort == level
			ui.ButtonBase().Label(effortName(level)).Role(ui.RoleRadio).Checked(chosen).Style(stylePill, s.When(chosen, styleRowSelected)).OnClick(func() {
				next := selected
				next.Effort = level
				choose(next)
			}).Children(func() { ui.Text(effortName(level)).Style(s.FontSize(13)) })
		}
	})
}

func assistantModelOptions(c *chat, catalog *runtime.ModelCatalog, query string, choose func(modelChoice)) {
	if catalog == nil {
		return
	}
	if catalog.Error != "" {
		assistantHint("Could not load models. " + catalog.Error)
	}
	for _, failure := range catalog.Failures {
		assistantHint(failure.Upstream + " · " + failure.Message)
	}
	filter := strings.ToLower(strings.TrimSpace(query))
	found := false
	for _, m := range catalog.Models {
		label := modelName(m.ID)
		if !strings.Contains(strings.ToLower(label+" "+m.ID+" "+m.Upstream), filter) {
			continue
		}
		found = true
		match := func() bool { choice := c.choice.Get(); return choice.Model == m.ID && choice.Upstream == m.Upstream }
		assistantModelRow(label, m.Upstream, match, func() {
			current := c.choice.Peek()
			if current.Model != m.ID || current.Upstream != m.Upstream {
				choose(modelChoice{Model: m.ID, Upstream: m.Upstream})
			}
		})
	}
	if !found && catalog.Error == "" {
		assistantHint("No matching models")
	}
}
