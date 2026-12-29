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

func (p *assistantEditor) modelPicker(a *app) {
	c := a.helpers[p.item.key()]
	if c == nil {
		assistantHint("This assistant is no longer available.")
		return
	}
	open := ui.NewSignal(false)
	button := ui.ButtonBase().Label("Chat model").Expanded(open).Style(s.Height(28), s.NoShrink(true), s.MaxWidth(320), s.Padding(0, 10), s.Gap(7), s.Align(s.Center), s.Radius(9), s.BorderWidth(1), s.BorderColor(colOutline), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver)), s.When(open, s.BorderColor(colBlue))).
		OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
		ui.Text(func() string {
			if model := c.choice.Get().Model; model != "" {
				return modelName(model)
			}
			return "Default model"
		}).Style(s.FontSize(13), s.FontWeight(s.Medium), s.SingleLine(true), s.MinWidth(0))
		ui.Show(func() bool { return c.choice.Get().Effort != "" }, func() {
			ui.Text(func() string { return effortName(c.choice.Get().Effort) }).Style(s.FontSize(13), s.TextColor(colMuted), s.NoShrink(true))
		})
		iconView(iconForward, colMuted).Style(square(12), s.Rotate(90))
	})
	ui.PopoverBase(button, open, func(panel ui.Element) {
		panel.Label("Choose a model").Style(stylePopover, s.Width(360), s.Padding(10), s.Gap(8))
		p.modelView(a, c)
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
}

func (p *assistantEditor) modelView(a *app, c *chat) {
	models := ui.NewSignal[*runtime.ModelCatalog](nil)
	problem := ui.NewSignal("")
	query := ui.NewSignal("")
	source := a.link(c)
	go func() {
		catalog := a.catalogOf(source, source.workspace)
		a.ui.Post(func() { models.Set(&catalog) })
	}()
	choose := func(choice modelChoice) {
		problem.Set("")
		if err := a.chooseAssistantModel(c, choice); err != nil {
			problem.Set("Could not save this model. " + err.Error())
		}
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(32), s.NoShrink(true), s.Padding(0, 10), s.Gap(8), s.Align(s.Center), s.Radius(9), s.Background(colStrip)).Children(func() {
		iconView(iconSearch, colMuted).Style(square(14))
		ui.TextInput(query).Placeholder("Search models or providers").Label("Search models").Style(styleField, s.Grow(1), s.MinWidth(0), s.Padding(0), s.Background(s.Transparent), s.BorderWidth(0), s.FontSize(13), s.Focused(s.BorderWidth(0))).Focus()
	})
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(260), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			assistantModelRow("Default model", "", func() bool { return c.choice.Get().Model == "" }, func() { choose(modelChoice{}) })
			ui.Dynamic(func() {
				if models.Get() == nil {
					ui.Row().Style(s.Height(30), s.Padding(0, 8), s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Spinner().Style(square(14))
						assistantHint("Loading models…")
					})
					return
				}
				assistantModelOptions(c, models.Get(), query.Get(), choose)
			})
		})
	})
	ui.Dynamic(func() { assistantEffortOptions(c, models.Get(), choose) })
	assistantProblem(problem)
	ui.Text("Switching provider can share earlier messages with the new one.").Style(s.FontSize(12), s.LineHeight(1.4), s.TextColor(colMuted), s.Padding(4))
}

func assistantModelRow(label, provider string, selected func() bool, choose func()) {
	ui.ButtonBase().Label(label).Role(ui.RoleRadio).Checked(selected).Style(styleRow, s.Height(32), s.Padding(0, 10), s.When(selected, styleRowSelected)).OnClick(choose).Children(func() {
		ui.Text(label).Style(styleRowText)
		if provider != "" {
			assistantHint(provider)
		}
		ui.Show(selected, func() { iconView(iconCheck, colLink).Style(square(15)) }, func() { ui.Box().Style(square(15)) })
	})
}

func assistantEffortOptions(c *chat, catalog *runtime.ModelCatalog, choose func(modelChoice)) {
	selected := c.choice.Get()
	if selected.Model == "" || catalog == nil || catalog.Error != "" {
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
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(12, 4, 0, 4), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colEdge)).Children(func() {
		ui.Text("Reasoning effort").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colSecondary))
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Padding(2), s.Radius(9), s.Background(colStrip)).Children(func() {
			for _, level := range append([]string{""}, efforts...) {
				chosen := selected.Effort == level
				ui.ButtonBase().Label(effortName(level)).Role(ui.RoleRadio).Checked(chosen).Style(s.Grow(1), s.Height(26), s.Padding(0, 8), s.Align(s.Center), s.Justify(s.Center), s.Radius(7), s.Cursor(s.CursorPointer), s.When(chosen, s.Background(colComposer), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: colShadow}))).OnClick(func() {
					next := selected
					next.Effort = level
					choose(next)
				}).Children(func() { ui.Text(effortName(level)).Style(s.FontSize(13)) })
			}
		})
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
