package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a *app) assistantsPage() {
	a.newAssistantForm()
	ui.Column().Style(s.Width(s.Fill), s.Padding(24, 0)).Children(func() {
		ui.Dynamic(func() {
			items := a.assistants.Get()
			if len(items) == 0 {
				assistantHint("No assistants available")
			}
			for _, item := range items {
				owner := a.assistantOwner(item)
				ui.ButtonBase().Label("Configure "+item.Name+" on "+owner).Style(styleRow, s.Height(54)).OnClick(func() { a.configureAssistant(item) }).Children(func() {
					ui.Image(avatarPicture(item.Avatar)).Fit(ui.Contain).Style(square(32))
					ui.Text(item.Name).Style(styleRowText)
					ui.Text(owner).Tooltip(item.Host).Style(s.TextColor(colMuted), s.FontSize(13), s.SingleLine(true))
					iconView(iconForward, colMuted).Style(square(14))
				})
			}
		})
	})
}

func assistantHint(text string) {
	ui.Text(text).Style(s.FontSize(13), s.TextColor(colMuted), s.LineHeight(1.4))
}

func (p *assistantEditor) view(a *app) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
		ui.ButtonBase().Label("All assistants").Style(stylePill, s.TextColor(colLink)).OnClick(func() { a.editingAssistant.Set(nil) }).Children(func() {
			iconView(iconBack, colLink).Style(square(14))
			ui.Text("All assistants").Style(s.FontSize(13))
		})
		ui.Box().Style(s.Grow(1))
		ui.Show(p.busy, func() {
			ui.Spinner().Style(square(14))
			ui.Text(func() string {
				if p.draft.Get() == nil {
					return "Loading…"
				}
				return "Updating…"
			}).Style(s.FontSize(13), s.TextColor(colMuted))
		}, func() {
			reload := func() { p.load(a) }
			ui.Show(func() bool {
				d := p.draft.Get()
				return d != nil && d.dirty()
			}, func() { confirmButton("Reload", "Discard changes", reload) }, func() { settingButton("Reload", reload) })
		})
	})
	asked := ui.NewSignal(false)
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(14), s.Padding(24, 0)).Children(func() {
		ui.Dynamic(func() {
			look := p.item.Avatar
			if c := a.helpers[p.item.key()]; c != nil {
				look = c.look.Get()
			}
			if d := p.draft.Get(); d != nil && p.tab.Get() == "Avatar" && d.shape.Get() != "custom" {
				preview := runtime.AvatarItem{Shape: d.shape.Get(), Material: d.material.Get(), Color: strings.ToLower(d.color.Get())}
				preview.Color = avatarHex(preview)
				avatarPreview(preview, 54)
				return
			}
			ui.Image(avatarPicture(look)).Fit(ui.Contain).Style(square(54))
		})
		ui.Column().Style(s.Gap(4), s.MinWidth(0), s.Grow(1)).Children(func() {
			ui.Text(p.item.Name).TooltipTruncated().Style(s.FontSize(24), s.SingleLine(true), s.LetterSpacing(-0.2))
			ui.Text(p.owner).Tooltip(p.item.Host).Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true))
		})
		ui.Show(func() bool { return !asked.Get() }, func() {
			settingButton("Remove assistant…", func() { asked.Set(true) }).Disabled(p.busy).Style(s.TextColor(colRed))
		})
	})
	p.removal(a, asked)
	ui.Show(func() bool { return p.problem.Get() != "" }, func() {
		ui.Text(p.problem).Selectable().Style(s.TextColor(colRed), s.Padding(0, 0, 14, 0), s.FontSize(13))
	})
	ui.DynamicOn(p.draft.Get, func(d *assistantDraft) {
		if d == nil {
			return
		}
		ui.Row().Style(s.Gap(4), s.Width(s.Fill), s.Padding(0, 0, 12, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colBorder)).Children(func() {
			for _, tab := range []string{"Profile", "Model", "Memory", "Avatar", "Projects", "Integrations"} {
				selected := func() bool { return p.tab.Get() == tab }
				ui.ButtonBase().Label(tab).AccessSelected(selected).Disabled(p.busy).Style(stylePill, s.Padding(0, 9), s.When(selected, styleRowSelected)).OnClick(func() { p.tab.Set(tab); p.status.Set(""); p.problem.Set("") }).Children(func() {
					ui.Text(tab).Style(s.FontSize(13), s.FontWeight(s.Medium))
				})
			}
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(14), s.Padding(20, 0)).Children(func() {
			ui.DynamicOn(p.tab.Get, func(tab string) {
				switch tab {
				case "Profile":
					p.profileView(a, d)
				case "Model":
					p.modelView(a)
				case "Integrations":
					a.integrationPanel(p.item, newAssistantOperation())
				case "Memory":
					p.memoryView(a, d)
				case "Avatar":
					p.avatarView(a, d)
				case "Projects":
					p.projectsView(a, d)
				}
			})
		})
	})
}

func (d *assistantDraft) dirty() bool {
	return d.instructions.Get() != d.profile.Instructions || !slices.Equal(d.selected.Get(), d.profile.Skills) || d.memory.Get() != d.savedMemory.Text || d.shape.Get() != d.avatar.Shape || d.material.Get() != d.avatar.Material || d.color.Get() != d.avatar.Color
}

func (p *assistantEditor) actions(title string, save, revert func()) {
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Medium), s.Grow(1))
		ui.Text(p.status).Style(s.FontSize(12), s.TextColor(colGreen))
		if save != nil {
			settingButton("Revert", func() { revert(); p.problem.Set(""); p.status.Set("") }).Disabled(p.busy)
			settingButton("Save "+p.tab.Peek(), save).Disabled(func() bool {
				if p.busy.Get() {
					return true
				}
				return p.tab.Get() == "Avatar" && p.draft.Get().shape.Get() == "custom"
			}).Style(s.Background(colBlue), s.TextColor(s.Hex("#ffffff")), s.Hover(s.Background(colLink)))
		}
	})
}

func (p *assistantEditor) textField(label, placeholder string, value *ui.Signal[string], lines int) {
	ui.TextArea(value).Lines(lines, lines).Placeholder(placeholder).OnChange(func() { p.status.Set("") }).Label(label).Disabled(p.busy).Style(styleField, s.Width(s.Fill), s.Padding(12), s.Radius(9), s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline), s.Focused(s.BorderColor(colBlue)), s.FontSize(14))
}

func (p *assistantEditor) profileView(a *app, d *assistantDraft) {
	if d.profileProblem != "" {
		assistantHint(d.profileProblem)
		return
	}
	p.actions("Instructions", func() { p.saveProfile(a, d) }, func() { d.instructions.Set(d.profile.Instructions); d.selected.Set(slices.Clone(d.profile.Skills)) })
	if d.profile.Description != "" {
		assistantHint(d.profile.Description)
	}
	p.textField("Standing instructions", "How should this assistant work?", d.instructions, 7)
	ui.Text("Skills").Style(s.FontSize(15), s.FontWeight(s.Medium), s.Padding(10, 0, 0, 0))
	names := slices.Clone(d.profile.Available)
	for _, name := range d.profile.Skills {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		assistantHint("No user skills are available on this runtime.")
		return
	}
	assistantHint("Choose up to four skills to load in order for project chats.")
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		for _, name := range names {
			missing := !slices.Contains(d.profile.Available, name)
			index := func() int { return slices.Index(d.selected.Get(), name) }
			ui.ButtonBase().Label(name).Role(ui.RoleCheckBox).Checked(func() bool { return index() >= 0 }).Disabled(func() bool { return p.busy.Get() || index() < 0 && (missing || len(d.selected.Get()) >= 4) }).Style(styleRow).OnClick(func() {
				d.selected.Set(toggled(d.selected.Peek(), name))
				p.status.Set("")
			}).Children(func() {
				ui.Box().Style(square(19), s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.BorderWidth(1), s.BorderColor(colOutline), s.When(func() bool { return index() >= 0 }, s.Background(colBlue))).Children(func() {
					ui.Text(func() string {
						if i := index(); i >= 0 {
							return fmt.Sprint(i + 1)
						}
						return ""
					}).Style(s.FontSize(12), s.TextColor(s.Hex("#ffffff")))
				})
				ui.Text(name).Style(styleRowText)
				if missing {
					assistantHint("Unavailable")
				}
			})
		}
	})
}

func (p *assistantEditor) memoryView(a *app, d *assistantDraft) {
	if d.savedMemory.Problem != "" {
		assistantHint(d.savedMemory.Problem)
		return
	}
	if d.savedMemory.Revision == "" {
		assistantHint("Update this runtime to edit memory.")
		ui.Text(d.memory).Selectable()
		return
	}
	p.actions("Memory", func() { p.saveMemory(a, d) }, func() { d.memory.Set(d.savedMemory.Text) })
	assistantHint("The assistant can also update these notes in its main chat.")
	p.textField("Assistant memory", "What should this assistant remember?", d.memory, 12)
	ui.Text(func() string { return fmt.Sprintf("%d / 32,000 characters", utf8.RuneCountInString(d.memory.Get())) }).Style(s.FontSize(12), s.TextColor(colMuted))
}

func (p *assistantEditor) projectsView(a *app, d *assistantDraft) {
	if d.projectProblem != "" {
		assistantHint(d.projectProblem)
		return
	}
	p.actions("Assigned projects", nil, nil)
	if len(d.projects) == 0 {
		assistantHint("No projects are registered on this runtime.")
		return
	}
	assistantHint("Changes take effect immediately. Unassigning keeps the project and its chats.")
	ui.Column().Style(s.Width(s.Fill)).Children(func() {
		for _, project := range d.projects {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10), s.Padding(0, 8), s.Height(48), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder)).Children(func() {
				iconView(iconFolder, colMuted).Style(square(16))
				ui.Text(project.Name).Style(styleRowText)
				ui.Dynamic(func() {
					action := "Assign"
					if slices.Contains(d.assigned.Get(), project.ID) {
						action = "Unassign"
					}
					overviewButton(action, action+" "+project.Name, func() { p.changeProject(a, d, project.ID) }).Disabled(p.busy)
				})
			})
		}
	})
}

func (p *assistantEditor) avatarView(a *app, d *assistantDraft) {
	p.actions("Shape", func() { p.saveAvatar(a, d) }, func() { d.shape.Set(d.avatar.Shape); d.material.Set(d.avatar.Material); d.color.Set(d.avatar.Color) })
	ui.Dynamic(func() {
		if p.busy.Get() {
			return
		}
		if d.avatar.Problem != "" {
			assistantHint(d.avatar.Problem)
		}
		if d.avatar.Shape == "custom" {
			assistantHint("Choose a shape to replace the custom avatar when you save.")
		}
	})
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Padding(10, 0)).Children(func() {
		for _, shape := range runtime.AvatarShapes {
			chosen := func() bool { return d.shape.Get() == shape }
			ui.ButtonBase().Label("Shape "+shape).Tooltip(shape).Role(ui.RoleRadio).Checked(chosen).Disabled(p.busy).Style(s.Grow(1), s.MinWidth(0), s.Height(68), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(colStrip)), s.When(chosen, s.Background(colSelected), s.BorderWidth(2), s.BorderColor(colBlue))).OnClick(func() { d.shape.Set(shape); p.status.Set("") }).Children(func() {
				ui.Dynamic(func() {
					look := runtime.AvatarItem{Shape: shape, Color: d.color.Get()}
					pic := presetPicture(look)
					if pic == nil {
						ui.Text(strings.ReplaceAll(shape, "-", " ")).Style(s.FontSize(12), s.SingleLine(true)).TooltipTruncated()
						return
					}
					ui.Image(pic).Fit(ui.Contain).Style(square(48))
				})
			})
		}
	})
	ui.Text("Material").Style(s.FontSize(14), s.FontWeight(s.Medium))
	ui.Row().Style(s.Gap(4)).Children(func() {
		for _, material := range runtime.AvatarMaterials {
			selected := func() bool { return d.material.Get() == material }
			ui.ButtonBase().Label(material).Role(ui.RoleRadio).Checked(selected).Disabled(p.busy).Style(stylePill, s.When(selected, styleRowSelected)).OnClick(func() { d.material.Set(material); p.status.Set("") }).Children(func() { ui.Text(material).Style(s.FontSize(13)) })
		}
	})
	ui.Text("Color").Style(s.FontSize(14), s.FontWeight(s.Medium), s.Padding(8, 0, 0, 0))
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		for _, color := range []string{"#ff6a1a", "#f59e0b", "#10b981", "#14b8a6", "#3b82f6", "#a855f7", "#ec4899"} {
			selected := func() bool { return d.color.Get() == color }
			ui.ButtonBase().Label(color).Role(ui.RoleRadio).Checked(selected).Disabled(p.busy).Style(square(28), s.Radius(14), s.Padding(3), s.Cursor(s.CursorPointer), s.When(selected, s.BorderWidth(2), s.BorderColor(colText))).OnClick(func() { d.color.Set(color); p.status.Set("") }).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(14), s.Background(s.Hex(color)))
			})
		}
		ui.TextInput(d.color).Placeholder("#rrggbb").OnChange(func() { p.status.Set("") }).Label("Hex color").Style(styleField, s.Width(100), s.Height(30), s.Padding(0, 11), s.FontSize(13)).Disabled(p.busy)
	})
}
