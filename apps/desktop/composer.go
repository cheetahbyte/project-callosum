package main

import (
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a *app) composerView(c *chat) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 24, 16, 24), s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth)).Children(func() {
			ui.Show(func() bool { return c.problem.Get() != "" }, func() {
				ui.Text(c.problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.Padding(0, composerInset, 10, composerInset))
			})
			ui.Show(func() bool { return len(c.turns.Get()) == 0 && c.isNew() }, a.locationStrip)
			ui.Column().Style(s.Width(s.Fill), s.MinHeight(98), s.Justify(s.SpaceBetween), s.Radius(22), s.Background(colComposer), s.BorderWidth(1), s.BorderColor(colOutline),
				s.Padding(12, 7, 7, 12), s.Gap(8)).Children(func() {
				ui.Show(func() bool { return len(c.files.Get()) > 0 }, func() { attachments(c) })
				ui.TextArea(c.draft).Placeholder(func() string {
					if c.live.Get() != nil {
						return "Add to the current work"
					}
					if c.assistant != "" {
						return "Message " + c.title.Get()
					}
					return "Do anything"
				}).Lines(1, 10).OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						a.submit()
						return true
					}
					return false
				}).Label("Message").Ref(&a.composer).Style(s.Width(s.Fill), s.MinHeight(20), s.Padding(0), s.Background(s.Transparent), s.BorderWidth(0), s.FontSize(14), s.Focused(s.BorderWidth(0)))
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6), s.Margin(0, 0, 0, -6)).Children(func() { a.toolbar(c) })
			})
		})
	})
}

func attachments(c *chat) {
	ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6)).Children(func() {
		ui.For(c.files, func(path string) string { return path }, func(path string) {
			ui.Row().Tooltip(path).Style(s.Align(s.Center), s.Gap(4), s.Height(26), s.Padding(0, 4, 0, 10), s.Radius(8), s.Background(colOutline)).Children(func() {
				ui.Text(filepath.Base(path)).Style(s.FontSize(12))
				ui.Box().Label("Remove "+filepath.Base(path)).Style(square(18), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).OnClick(func() {
					c.files.Set(slices.DeleteFunc(slices.Clone(c.files.Peek()), func(x string) bool { return x == path }))
				}).Children(func() { ui.Icon(iconClose.get()).Style(square(12)) })
			})
		})
	})
}

func (a *app) locationStrip() {
	ui.Row().Style(s.AlignSelf(s.Stretch), s.Margin(0, composerInset, -24, composerInset), s.Height(64), s.Padding(0, 10, 24, 10), s.Gap(14), s.Align(s.Center),
		s.Background(colStrip), s.Radius(18, 18, 0, 0)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(7), s.Padding(0, 6)).Children(func() {
			ui.Icon(iconComputer.get()).Style(square(16))
			ui.Text("This computer").Style(s.FontSize(13))
		})
		button := ui.Row().Label("Choose project").Style(stylePill, s.TextColor(colMuted), s.When(func() bool { return a.project.Get() != "" }, s.TextColor(colText))).
			OnClick(func() { a.projectMenu.Set(!a.projectMenu.Peek()) }).Children(func() {
			ui.Icon(iconFolder.get()).Style(square(16))
			ui.Text(func() string { return projectName(a.project.Get()) }).Style(s.FontSize(13))
		})
		ui.PopoverBase(button, a.projectMenu, func(panel ui.Element) {
			panel.Style(stylePopover, s.Width(260))
			for _, dir := range a.projects.Peek() {
				menuItem(filepath.Base(dir), a.project.Peek() == dir, func() {
					a.projectMenu.Set(false)
					a.selectProject(dir)
				})
			}
			menuItem("Add project…", false, func() {
				a.projectMenu.Set(false)
				a.addProject()
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 6})
	})
}

func menuItem(label string, selected bool, click func()) {
	ui.Row().Label(label).Style(styleMenuItem).OnClick(click).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if selected {
			ui.Icon(iconCheck.get()).Style(square(14), s.TextColor(colText))
		}
	})
}

func (a *app) toolbar(c *chat) {
	iconButton(iconPlus, "Attach files", 18, func() {
		if a.chooseFiles != nil {
			a.chooseFiles(func(paths []string) { c.files.Set(append(slices.Clone(c.files.Peek()), paths...)) })
		}
	}).Style(s.TextColor(colText), s.Hover(s.Background(colOutline)))
	ui.Text("Full access").Tooltip("Agents can edit files and run commands as you, without asking").Style(s.FontSize(13), s.TextColor(colOrange))
	ui.Box().Style(s.Grow(1))
	a.modelPicker(c)
	typing := ui.NewMemo(func() bool { return strings.TrimSpace(c.draft.Get()) != "" })
	stops := ui.NewMemo(func() bool { return c.live.Get() != nil && !typing.Get() })
	ui.Box().Label(func() string {
		if stops.Get() {
			return "Stop"
		}
		return "Send"
	}).Style(square(28), s.Radius(99), s.Align(s.Center), s.Justify(s.Center), s.Background(colText), s.TextColor(colCanvas), s.Cursor(s.CursorPointer),
		s.When(func() bool { return !stops.Get() && !typing.Get() }, s.Background(colMuted))).OnClick(func() {
		if stops.Peek() {
			a.stop()
			return
		}
		a.submit()
	}).Children(func() {
		ui.Show(stops, func() { ui.Icon(iconStop.get()).Style(square(18)) }, func() { ui.Icon(iconSend.get()).Style(square(17)) })
	})
}

func (a *app) modelPicker(c *chat) {
	current := a.choiceOf(c)
	button := ui.Row().Label("Model").Style(stylePill).OnClick(func() {
		open := !a.modelMenu.Peek()
		a.modelMenu.Set(open)
		if open {
			a.loadModels()
		}
	}).Children(func() {
		ui.Text(func() string {
			if model := current.Get().Model; model != "" {
				return model
			}
			return "Default model"
		}).Style(s.FontSize(13))
		ui.Text(func() string { return current.Get().Effort }).Style(s.FontSize(13), s.TextColor(colMuted))
	})
	ui.PopoverBase(button, a.modelMenu, func(panel ui.Element) {
		panel.Style(stylePopover, s.Width(300))
		ui.Dynamic(func() {
			catalog, choice := a.catalog.Get(), current.Get()
			a.modelList(c, catalog, choice)
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 6})
}

func (a *app) modelList(c *chat, catalog runtime.ModelCatalog, choice modelChoice) {
	i := slices.IndexFunc(catalog.Models, func(m runtime.CatalogModel) bool { return m.Upstream == choice.Upstream && m.ID == choice.Model })
	if i >= 0 && len(catalog.Models[i].Efforts) > 0 {
		menuTitle("Reasoning")
		for _, effort := range append([]string{""}, catalog.Models[i].Efforts...) {
			label := effort
			if label == "" {
				label = "Default"
			}
			menuItem(label, choice.Effort == effort, func() {
				a.choose(c, modelChoice{Upstream: choice.Upstream, Model: choice.Model, Effort: effort})
			})
		}
	}
	menuTitle("Model")
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(320)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
			menuItem("Default model", choice.Model == "", func() { a.choose(c, modelChoice{}) })
			for _, m := range catalog.Models {
				label := m.ID
				if len(catalog.Upstreams) > 1 {
					label += " · " + m.Upstream
				}
				menuItem(label, m.Upstream == choice.Upstream && m.ID == choice.Model, func() {
					a.choose(c, modelChoice{Upstream: m.Upstream, Model: m.ID})
				})
			}
		})
	})
	switch {
	case catalog.Error != "":
		menuTitle(catalog.Error)
	case catalog.Version == 0:
		menuTitle("Loading models…")
	}
}

func menuTitle(text string) {
	ui.Text(text).Style(s.FontSize(12), s.TextColor(colMuted), s.Padding(6, 10, 4, 10))
}
