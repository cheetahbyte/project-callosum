package main

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a *app) composerView(c *chat) {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, 24, 16, 24), s.NoShrink(true), s.ZIndex(1)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth)).Children(func() {
			a.questionsView(c)
			a.queueView(c)
			problemView(c)
			a.destinationWarning(c)
			skills := newSkillMenu(a, c)
			a.showSkills = skills.openPicker
			skills.view()
			fresh := func() bool { return len(c.turns.Get()) == 0 && c.isNew() }
			if c.place != nil {
				a.placeStrip(c)
			} else {
				ui.Show(func() bool { return fresh() && !skills.visible() }, func() { a.locationStrip(c) })
			}
			prompt := "Do anything"
			if !c.isNew() {
				prompt = "Work with Callosum"
			}
			ui.Shortcut(ui.Cmd, ui.KeyU, func() { a.attachFiles(c) })
			wrapped := ui.NewSignal(false)
			tall := ui.NewMemo(func() bool {
				t := c.tab.Get()
				return fresh() || wrapped.Get() || a.tabsOpen.Get() && t != nil && t.kind == tabSide
			})
			composerDrop(ui.Column().Style(s.Width(s.Fill), s.Radius(23), s.Background(colComposer), s.BorderWidth(1), s.BorderColor(colEdge), s.Padding(8), s.Gap(8),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 40, Color: colComposerShadow})), c, func() {
				ui.Show(func() bool { return len(c.files.Get()) > 0 }, func() { attachments(c) })
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(5)).Children(func() {
					composerPlus(skills)
					a.messageField(c, prompt, skills).Ref(&a.composer).Style(s.Grow(1), s.Basis(0), s.MinWidth(0),
						s.When(tall, s.Order(-1), s.Basis(s.Percent(100)), s.MinHeight(49), s.Padding(6, 5, 0, 5)))
					a.composer.DrawOver(func(_ *ui.Painter, r ui.Rect) { a.wrapComposer(c, wrapped, r.H) })
					ui.Box().Style(s.When(tall, s.Grow(1)))
					a.modelPicker(c, tall)
					a.sendButton(c, colText, colCanvas, skills)
				})
			})
		})
	})
}

// wrapComposer gives the text a row of its own once it wraps, and keeps it
// until the draft is empty, so that the layout does not jump while typing.
func (a *app) wrapComposer(c *chat, wrapped *ui.Signal[bool], height float32) {
	want := c.draft.Peek() != "" && (wrapped.Peek() || height > 30)
	if want != wrapped.Peek() {
		a.ui.Post(func() { wrapped.Set(want) })
	}
}

func problemView(c *chat) {
	if c.assistant != "" {
		ui.Show(func() bool { return c.avatarProblem.Get() != "" }, func() {
			text := func() string { return "Avatar: " + c.avatarProblem.Get() }
			ui.Text(text).Tooltip(text).Selectable().Style(s.FontSize(12), s.TextColor(colRed), s.MaxLines(2), s.Padding(0, composerInset, 8, composerInset))
		})
	}
	for _, problem := range []*ui.Signal[string]{c.unreadable, c.problem, c.attachmentProblem} {
		ui.Show(func() bool { return problem.Get() != "" }, func() {
			ui.Text(problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.Padding(0, composerInset, 10, composerInset))
		})
	}
}

func (a *app) messageField(c *chat, placeholder string, skills *skillMenu) ui.Element {
	clipboard := ui.Current().Clipboard()
	field := ui.TextArea(c.draft)
	if skills != nil {
		skills.field = field
		field.OnChange(skills.edit)
	}
	return field.OnPaste(func(text string) bool {
		return a.pasteAttachment(c, clipboard, text)
	}).Placeholder(func() string {
		if c.live.Get() != nil && c.assistant == "" && c.side == nil {
			return "Add to the current work"
		}
		return placeholder
	}).Lines(1, 10).OnTextKey(func(k ui.TextKey) bool {
		if k.Key == ui.KeyEnter && k.Mods == ui.Alt {
			a.optionEnter(c)
			return true
		}
		if skills != nil && skills.key(k) {
			return true
		}
		if k.Key == ui.KeyEnter && k.Mods == 0 {
			a.submit(c)
			return true
		}
		return false
	}).Label("Message").Style(styleField, s.MinHeight(20), s.Padding(0), s.Background(s.Transparent), s.BorderWidth(0), s.FontSize(14), s.PlaceholderColor(colPlaceholder), s.Focused(s.BorderWidth(0)))
}

func (a *app) locationStrip(c *chat) {
	ui.Row().Style(s.AlignSelf(s.Stretch), s.Margin(0, composerInset, -24, composerInset), s.Height(64), s.Padding(0, 10, 24, 10), s.Gap(14), s.Align(s.Center),
		s.Background(colStrip), s.Radius(18, 18, 0, 0)).Children(func() {
		a.chatDestination(c)
		ui.Show(func() bool { return a.destinationOf(c).Host != "" }, func() {
			ui.Show(func() bool { return !a.destinationOf(c).onComputer() }, func() { a.servedFolder(c) })
		}, a.projectPill)
	})
}

func (a *app) projectPill() {
	ui.Row().Children(func() {
		button := ui.Row().Label("Choose project").Style(stylePill, s.TextColor(colMuted), s.When(func() bool { return a.project.Get() != "" }, s.TextColor(colText))).
			OnClick(func() { a.projectMenu.Set(!a.projectMenu.Peek()) }).Children(func() {
			iconView(iconFolder, colText).Style(square(16))
			ui.Text(func() string { return a.projectName(a.project.Get()) }).Style(s.FontSize(13))
		})
		ui.PopoverBase(button, a.projectMenu, func(panel ui.Element) {
			panel.Style(stylePopover, s.Width(260))
			for _, dir := range a.projects.Peek() {
				menuItem(filepath.Base(dir), a.project.Peek() == dir, func() {
					a.projectMenu.Set(false)
					a.selectProject(dir)
				})
			}
			menuItem("No project", a.isLoose(a.project.Peek()), func() {
				a.projectMenu.Set(false)
				a.newLooseChat()
			})
			menuItem("Add project…", false, func() {
				a.projectMenu.Set(false)
				a.addProject()
			})
		}, ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 6})
	})
}

func menuItem(label string, selected bool, click func()) ui.Element {
	return ui.Row().Label(label).Style(styleMenuItem).OnClick(click).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		if selected {
			iconView(iconCheck, colText).Style(square(14), s.TextColor(colText))
		}
	})
}

func composerPlus(skills *skillMenu) {
	open := func() bool { return skills.mode.Get() == skillsAdd }
	ui.Box().Label("Composer actions").Tooltip("Add files and more").Style(styleIconButton, s.Radius(14), s.Hover(s.Background(colControl)), s.When(open, s.Background(colControl))).
		OnClick(skills.toggleAdd).Children(func() { iconView(iconPlus, colText).Style(square(15)) })
}

func (a *app) attachFiles(c *chat) {
	if a.chooseFiles != nil {
		a.chooseFiles(func(paths []string) { addFiles(c, paths) })
	}
}

func (a *app) attachButton(c *chat) ui.Element {
	return iconButton(iconAttach, "Attach files", 18, func() { a.attachFiles(c) }).Style(s.TextColor(colText), s.Hover(s.Background(colOutline)))
}

func (a *app) sendButton(c *chat, fill, mark s.Color, skills *skillMenu) ui.Element {
	typing := ui.NewMemo(func() bool { return strings.TrimSpace(c.draft.Get()) != "" })
	stops := ui.NewMemo(func() bool { return c.live.Get() != nil && !typing.Get() })
	return ui.Box().Label(func() string {
		if stops.Get() {
			return "Stop"
		}
		return "Send"
	}).Style(square(28), s.Radius(99), s.Align(s.Center), s.Justify(s.Center), s.Background(fill), s.TextColor(mark), s.Cursor(s.CursorPointer),
		s.When(func() bool { return !stops.Get() && !typing.Get() }, s.Background(fill.Mix(colComposer, 0.45)))).OnClick(func() {
		if skills != nil && skills.visible() && skills.key(ui.TextKey{Key: ui.KeyEnter}) {
			return
		}
		if stops.Peek() {
			a.stop(c)
			return
		}
		a.submit(c)
	}).Children(func() {
		ui.Show(stops, func() { iconView(iconStop, mark).Style(square(18)) }, func() { iconView(iconSend, mark).Style(square(17)) })
	})
}

func (a *app) toggleModels() {
	open := !a.modelMenu.Peek()
	a.modelMenu.Set(open)
	if open {
		a.loadModels(false)
	}
}

func (a *app) modelPicker(c *chat, full *ui.Memo[bool]) {
	current := func() modelChoice { return a.choiceOf(c).Get() }
	button := ui.Row().Label("Model").Tooltip("Select model and effort").Style(stylePill, s.MinWidth(0)).OnClick(a.toggleModels).Children(func() {
		ui.Text(func() string {
			if model := current().Model; model != "" {
				if full.Get() {
					return modelName(model)
				}
				return strings.TrimPrefix(modelName(model), "GPT-")
			}
			return "Default model"
		}).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(190))
		ui.Show(func() bool { return current().Effort != "" }, func() {
			ui.Text(func() string { return effortName(current().Effort) }).Style(s.FontSize(13), s.TextColor(colMuted), s.NoShrink(true))
		})
	})
	a.modelPopover(button, c, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: 6})
}

func (a *app) modelPopover(anchor ui.Element, c *chat, at ui.Placement) {
	ui.PopoverBase(anchor, a.modelMenu, func(panel ui.Element) {
		panel.Style(stylePopover, s.Width(266), s.Radius(16))
		listing := ui.NewSignal(false)
		target := ui.NewMemo(func() modelChoice {
			value := a.choiceOf(c).Get()
			value.Effort = ""
			return value
		})
		ui.Dynamic(func() {
			catalog := a.catalog.Get()
			choice := target.Get()
			defer func() {
				if catalog.Error != "" {
					menuTitle(catalog.Error)
				}
				for _, failure := range catalog.Failures {
					menuTitle(failure.Upstream + ": " + failure.Message)
				}
			}()
			if !listing.Get() {
				for _, m := range catalog.Models {
					if m.ID == choice.Model && m.Upstream == choice.Upstream && len(m.Efforts) > 0 {
						a.effortPicker(c, a.choiceOf(c).Peek(), m.Efforts, func() { listing.Set(true) })
						return
					}
				}
			}
			a.modelList(c, catalog, choice, listing)
		})
	}, at)
}

func effortName(level string) string {
	if level == "" {
		return "Default"
	}
	return strings.ToUpper(level[:1]) + level[1:]
}

var iconBolt = newIcon(`<path d="M12.26 5.74L6.84 12.37C6.6 12.67 6.55 13.08 6.71 13.43C6.88 13.77 7.23 14 7.61 14L10.81 14C10.98 14 11.15 14.08 11.26 14.21C11.37 14.34 11.42 14.51 11.4 14.68L11 17.5C10.95 17.94 11.18 18.35 11.59 18.53C11.99 18.71 12.46 18.6 12.74 18.26L18.16 11.63C18.4 11.33 18.45 10.92 18.29 10.57C18.12 10.23 17.77 10 17.39 10L14.19 10C14.02 10 13.85 9.92 13.74 9.79C13.63 9.66 13.58 9.49 13.6 9.32L14 6.5C14.05 6.06 13.82 5.65 13.41 5.47C13.01 5.29 12.54 5.4 12.26 5.74Z"/>`)

func (a *app) effortPicker(c *chat, choice modelChoice, efforts []string, showModels func()) {
	levels := append([]string{""}, efforts...)
	position := ui.NewSignal(float64(max(0, slices.Index(levels, choice.Effort))))
	set := func(i int) {
		position.Set(float64(i))
		choice.Effort = levels[i]
		if a.choiceOf(c).Peek() != choice {
			a.choose(c, choice)
		}
	}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		iconButton(iconBolt, "Lowest supported effort", 15, func() { set(1) })
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { return effortName(a.choiceOf(c).Get().Effort) }).Style(s.FontSize(15), s.TextColor(colLink))
			ui.Row().Label("Select model").OnClick(showModels).Style(stylePill, s.Height(24), s.TextColor(colMuted)).Children(func() {
				ui.Text(modelName(choice.Model)).Tooltip(choice.Model).Style(s.FontSize(12), s.SingleLine(true), s.MaxWidth(150))
				iconView(iconForward, colMuted).Style(square(10))
			})
		})
		a.reloadModelsButton()
	})
	slider := ui.StepSlider(position, 0, float64(len(efforts)), 1).Label("Reasoning effort").FocusRing(false).
		Style(s.Margin(5, 4, 1, 4), s.Height(36)).OnChange(func() { set(int(position.Peek())) })
	a.dragEffort(slider, position, len(efforts))
}

func (a *app) dragEffort(slider ui.Element, position *ui.Signal[float64], steps int) {
	const inset = 17
	var dragging bool
	var pointer float32
	var released time.Time
	slider.OnPointer(func(e ui.PointerEvent) {
		if e.Button != 0 && e.Kind != ui.PointerCancel {
			return
		}
		switch e.Kind {
		case ui.PointerPress, ui.PointerMove:
			if e.Kind == ui.PointerMove && !dragging {
				return
			}
			dragging = true
			released = time.Time{}
			pointer = max(0, min(1, (e.X-inset)/max(1, slider.Bounds().W-2*inset)))
		case ui.PointerRelease, ui.PointerCancel:
			dragging = false
			released = a.ui.Now()
		}
		slider.Repaint()
	})
	slider.Draw(func(p *ui.Painter, r ui.Rect) {
		y := r.Y + r.H/2
		fraction := float32(position.Peek()) / float32(steps)
		if dragging {
			fraction = pointer
		} else if !released.IsZero() && !p.ReduceMotion() {
			remaining := 1 - float32(p.Now().Sub(released))/float32(140*time.Millisecond)
			if remaining > 0 {
				fraction += (pointer - fraction) * remaining * remaining * remaining
				p.AnimationFrame()
			}
		}
		step := (r.W - 2*inset) / float32(steps)
		start := r.X + inset
		x := start + fraction*(r.W-2*inset)
		p.Fill(ui.Rect{X: start - 12, Y: y - 12, W: r.W - 2*inset + 24, H: 24}, colOutline, 12)
		if x > start {
			p.Fill(ui.Rect{X: start - 12, Y: y - 12, W: x - start + 24, H: 24}, colBlue, 12)
		}
		for i := range steps + 1 {
			color := s.RGBA(128, 128, 128, 0.52)
			if start+float32(i)*step < x {
				color = s.RGBA(255, 255, 255, 0.45)
			}
			p.Fill(ui.Rect{X: start + float32(i)*step - 2, Y: y - 2, W: 4, H: 4}, color, 2)
		}
		p.Fill(ui.Rect{X: x - 15, Y: y - 14, W: 30, H: 30}, s.RGBA(0, 0, 0, 0.12), 15)
		if slider.FocusVisible() {
			p.Fill(ui.Rect{X: x - 16, Y: y - 16, W: 32, H: 32}, colLink, 16)
		}
		p.Fill(ui.Rect{X: x - 14, Y: y - 14, W: 28, H: 28}, s.Hex("#FFFFFF"), 14)
	})
}

func (a *app) modelList(c *chat, catalog runtime.ModelCatalog, choice modelChoice, listing *ui.Signal[bool]) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		menuTitle("Select model")
		ui.Box().Style(s.Grow(1))
		a.reloadModelsButton()
	})
	ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(320)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
			menuItem("Default model", choice.Model == "", func() { a.choose(c, modelChoice{}); a.modelMenu.Set(false) })
			counts := make(map[string]int)
			for _, m := range catalog.Models {
				counts[modelName(m.ID)]++
			}
			for _, m := range catalog.Models {
				label := modelName(m.ID)
				if counts[label] > 1 {
					label += " · " + m.Upstream
				}
				menuItem(label, m.Upstream == choice.Upstream && m.ID == choice.Model, func() {
					if choice.Upstream != m.Upstream || choice.Model != m.ID {
						a.choose(c, modelChoice{Upstream: m.Upstream, Model: m.ID})
					}
					if len(m.Efforts) == 0 {
						a.modelMenu.Set(false)
						return
					}
					listing.Set(false)
				}).Tooltip(m.ID + " · " + m.Upstream)
			}
		})
	})
	if catalog.Version == 0 {
		menuTitle("Loading models…")
	}
}

func (a *app) reloadModelsButton() {
	ui.Show(a.loadingModels, func() {
		ui.Box().Style(square(28), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Spinner().Style(square(15)) })
	}, func() { iconButton(iconRefresh, "Reload models", 15, func() { a.loadModels(true) }) })
}

func menuTitle(text string) {
	ui.Text(text).Style(s.FontSize(12), s.TextColor(colMuted), s.Padding(6, 10, 4, 10))
}
