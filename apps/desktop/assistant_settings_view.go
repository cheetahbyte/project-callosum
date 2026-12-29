package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	tabProfile  = "Profile"
	tabMemory   = "Memory"
	tabProjects = "Projects & tools"
)

var (
	styleAvatarTile  = s.Of(s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(colStrip))
	stylePrimary     = s.Of(s.Background(colBlue), s.BorderColor(colBlue), s.TextColor(s.Hex("#ffffff")), s.Hover(s.Background(colBlue), s.Opacity(0.9)))
	styleAreaField   = s.Of(styleField, s.Width(s.Fill), s.Padding(12, 14), s.Radius(12), s.Background(colCanvas), s.BorderWidth(1), s.BorderColor(colOutline), s.Focused(s.BorderColor(colBlue)), s.FontSize(14))
	styleDialogScrim = s.Of(s.Justify(s.Center), s.Padding(20, 20, 196, sidebarWidth+20), s.Background(s.RGBA(0, 0, 0, 0.16)))
	styleDialog      = s.Of(s.Width(s.Fill), s.Padding(22), s.Gap(0), s.TextColor(colText))
)

func assistantHint(text string) {
	ui.Text(text).Style(s.FontSize(13), s.TextColor(colMuted), s.LineHeight(1.4))
}

func assistantProblem(problem *ui.Signal[string]) {
	ui.Show(func() bool { return problem.Get() != "" }, func() {
		ui.Text(problem).Selectable().Style(s.TextColor(colRed), s.FontSize(13), s.LineHeight(1.4))
	})
}

func dialogTitle(title string) {
	ui.Text(title).Style(s.FontSize(17), s.FontWeight(s.Medium))
}

func formField(title string, control func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Margin(18, 0, 0, 0)).Children(func() {
		ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colSecondary))
		control()
	})
}

func dialogNote[V ui.StringValue](text V) {
	ui.Text(text).Style(s.FontSize(13), s.TextColor(colMuted), s.LineHeight(1.4), s.Margin(10, 0, 0, 0))
}

func dialogProblem(problem *ui.Signal[string]) {
	ui.Show(func() bool { return problem.Get() != "" }, func() {
		ui.Text(problem).Selectable().Style(s.TextColor(colRed), s.FontSize(13), s.LineHeight(1.4), s.Margin(12, 0, 0, 0))
	})
}

func dialogActions(busy *ui.Signal[bool], buttons func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8), s.Margin(22, 0, 0, 0)).Children(func() {
		ui.Show(busy, func() { ui.Spinner().Style(square(14)) })
		buttons()
	})
}

func (a *app) runtimeChoices(verb string, host *ui.Signal[string], op assistantOperation) {
	choice := func(address, title string) {
		chosen := func() bool { return host.Get() == address }
		ui.Row().Label(verb+" "+title).Tooltip(address).Role(ui.RoleRadio).Checked(chosen).Focusable().Disabled(op.busy).
			Style(s.Width(s.Fill), s.Height(34), s.Padding(0, 11), s.Gap(8), s.Align(s.Center), s.Radius(9), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver)), s.When(chosen, s.Background(colControl), s.Hover(s.Background(colControl)))).
			OnClick(func() { op.problem.Set(""); host.Set(address) }).Children(func() {
			ui.Text(title).Style(s.FontSize(14), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Show(chosen, func() { iconView(iconCheck, colLink).Style(square(16)) })
		})
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		choice("", "This Mac")
		ui.Dynamic(func() {
			for _, h := range a.hosts.Get() {
				choice(h.address, h.title())
			}
		})
	})
}

func actionItem(label string, click func()) ui.Element {
	return ui.ButtonBase().Label(label).Style(styleMenuItem, s.Height(32)).OnClick(click).Children(func() {
		ui.Text(label).Style(s.FontSize(14), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	})
}

func pageHeader(title, action string, click func()) {
	ui.Row().Style(s.Width(s.Fill), s.Height(34), s.Align(s.Center), s.Gap(16)).Children(func() {
		ui.Text(title).Style(s.FontSize(24), s.Height(34), s.LetterSpacing(-0.2), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		iconSettingButton(iconPlus, colText, action, click)
	})
}

func tableList(rows func()) {
	ui.Column().Style(s.Width(s.Fill), s.Margin(24, 0, 0, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colBorder)).Children(rows)
}

func tableCells(name, second, third, last func()) {
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(12), s.Align(s.Center)).Children(name)
	ui.Row().Style(s.Width(150), s.NoShrink(true), s.Align(s.Center)).Children(second)
	ui.Row().Style(s.Width(210), s.NoShrink(true), s.Align(s.Center)).Children(third)
	ui.Row().Style(s.Width(28), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(last)
}

func tableHeader(name, second, third string) {
	title := func(text string) func() {
		return func() { ui.Text(text).Style(s.FontSize(12), s.TextColor(colMuted)) }
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(28), s.Gap(12), s.Align(s.Center)).Children(func() {
		tableCells(title(name), title(second), title(third), func() {})
	})
}

func cellText[V ui.StringValue](text V) ui.Element {
	return ui.Text(text).TooltipTruncated().Style(s.FontSize(13), s.TextColor(colSecondary), s.SingleLine(true), s.MinWidth(0))
}

func noteLine[V ui.StringValue](text V, color s.Color) {
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(40), s.Align(s.Center)).Children(func() {
		ui.Text(text).Selectable().Style(s.FontSize(13), s.TextColor(color), s.LineHeight(1.4), s.Grow(1), s.MinWidth(0))
	})
}

func emptyState(text string) {
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Margin(120, 0, 0, 0)).Children(func() {
		ui.Text(text).Style(s.FontSize(13), s.TextColor(colMuted))
	})
}

func detailList(rows func()) ui.Element {
	return ui.Column().Style(s.Width(s.Fill), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colBorder)).Children(rows)
}

func detailRow(content func()) ui.Element {
	return ui.Row().Style(s.Width(s.Fill), s.MinHeight(44), s.Padding(6, 0), s.Gap(12), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder)).Children(content)
}

func detailText(title, about string) {
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text(title).TooltipTruncated().Style(s.FontSize(14), s.SingleLine(true), s.MinWidth(0))
		if about != "" {
			ui.Text(about).TooltipTruncated().Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0))
		}
	})
}

func iconSettingButton(glyph *icon, color s.Color, label string, click func()) {
	ui.ButtonBase().Label(label).Style(s.Height(28), s.Padding(0, 11), s.Gap(6), s.NoShrink(true), s.Align(s.Center), s.Radius(9), s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected))).OnClick(click).Children(func() {
		iconView(glyph, color).Style(square(14))
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium))
	})
}

func assistantSection(title string, control func(), body func()) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(28), s.Align(s.Center), s.Gap(12)).Children(func() {
			ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0))
			if control != nil {
				control()
			}
		})
		body()
	})
}

func (a *app) assistantsPage() {
	adding := ui.NewSignal(false)
	a.newAssistantDialog(adding)
	pageHeader("Assistants", "New assistant", func() { adding.Set(true) })
	ui.Dynamic(func() {
		items, hosts := slices.Clone(a.assistants.Get()), a.hosts.Get()
		slices.SortStableFunc(items, func(x, y assistant) int { return compareNames(x.Name, y.Name) })
		if len(items) > 0 {
			tableList(func() {
				tableHeader("Name", "Lives on", "Projects")
				for _, item := range items {
					a.assistantTableRow(item)
				}
			})
		}
		settled := true
		for _, h := range hosts {
			state, title := h.state.Get(), h.title()
			settled = settled && state == hostReady
			if state == hostReady || slices.ContainsFunc(items, func(x assistant) bool { return x.Host == h.address }) {
				continue
			}
			switch state {
			case hostOffline:
				noteLine(title+" is offline. Its assistants show when it’s back.", colMuted)
			case hostLocked:
				noteLine("Allow access to "+title+" in Hosts to see its assistants.", colMuted)
			default:
				noteLine(title+" is connecting…", colMuted)
			}
		}
		if len(items) == 0 && settled {
			emptyState("No assistants yet")
		}
	})
}

func (a *app) assistantTableRow(item assistant) {
	owner := a.assistantOwner(item)
	away := func() bool { return a.hostStatus(item.Host) != "Connected" }
	ui.Row().Label("Configure "+item.Name+" on "+owner).Role(ui.RoleButton).Focusable().
		Style(s.Width(s.Fill), s.MinHeight(48), s.Gap(12), s.Align(s.Center), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver))).
		OnClick(func() { a.configureAssistant(item) }).Children(func() {
		tableCells(func() {
			ui.Image(avatarPicture(item.Avatar)).Fit(ui.Contain).Style(square(28))
			ui.Text(item.Name).TooltipTruncated().Style(s.FontSize(14), s.SingleLine(true), s.MinWidth(0))
		}, func() {
			cellText(func() string {
				if away() {
					return owner + " · " + a.hostStatus(item.Host)
				}
				return owner
			}).Style(s.When(away, s.TextColor(colMuted)))
		}, func() {
			if names := projectNames(item.Projects); len(item.Projects) > 0 {
				cellText(names)
			} else {
				cellText(names).Style(s.TextColor(colMuted))
			}
		}, func() { iconView(iconForward, colMuted).Style(square(12)) })
	})
}

func (a *app) hostStatus(address string) string {
	h := a.host(address)
	if h == nil {
		return "Connected"
	}
	switch h.state.Get() {
	case hostConnecting:
		return "Connecting…"
	case hostOffline:
		return "Offline"
	case hostLocked:
		return "Allow access in Hosts"
	default:
		return "Connected"
	}
}

// projectNames is empty for a runtime that does not report projects.
func projectNames(projects []runtime.AssistantProjectItem) string {
	if projects == nil {
		return ""
	}
	if len(projects) == 0 {
		return "None"
	}
	names := make([]string, len(projects))
	for i, p := range projects {
		names[i] = p.Name
	}
	return strings.Join(names, ", ")
}

func (p *assistantEditor) view(a *app) {
	p.removeDialog(a)
	ui.Row().Style(s.Height(20), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.ButtonBase().Label("All assistants").Style(s.Cursor(s.CursorPointer), s.TextColor(colLink)).OnClick(func() { a.editingAssistant.Set(nil) }).Children(func() {
			ui.Text("Assistants").Style(s.FontSize(13))
		})
		iconView(iconForward, colMuted).Style(square(12))
		ui.Text(p.item.Name).Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true))
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(16), s.Padding(18, 0, 24, 0)).Children(func() {
		p.avatarButton(a)
		ui.Column().Style(s.Gap(2), s.MinWidth(0), s.Grow(1)).Children(func() {
			ui.Text(p.item.Name).TooltipTruncated().Style(s.FontSize(24), s.Height(34), s.SingleLine(true), s.LetterSpacing(-0.2))
			ui.Text("Lives on "+p.owner).Tooltip(p.item.Host).Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true))
		})
		ui.Show(p.busy, func() {
			ui.Spinner().Style(square(14))
			ui.Text(func() string {
				if p.draft.Get() == nil {
					return "Loading…"
				}
				return "Updating…"
			}).Style(s.FontSize(13), s.TextColor(colMuted))
		}, func() { ui.Text(p.status).Style(s.FontSize(13), s.TextColor(colGreen)) })
		iconSettingButton(iconChat, colText, "Open chat", func() {
			a.settings.Set("")
			a.openAssistant(p.item)
		})
		p.moreMenu(a)
	})
	ui.Show(func() bool { return p.problem.Get() != "" }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 14, 0)).Children(func() { assistantProblem(p.problem) })
	})
	ui.DynamicOn(p.draft.Get, func(d *assistantDraft) {
		if d == nil {
			return
		}
		ui.Row().Style(s.Gap(4), s.Width(s.Fill), s.Padding(0, 0, 12, 0), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colBorder)).Children(func() {
			for _, tab := range []string{tabProfile, tabMemory, tabProjects} {
				selected := func() bool { return p.tab.Get() == tab }
				ui.ButtonBase().Label(tab).AccessSelected(selected).Disabled(p.busy).Style(stylePill, s.Padding(0, 11), s.TextColor(colSecondary), s.When(selected, styleRowSelected)).OnClick(func() { p.tab.Set(tab); p.status.Set(""); p.problem.Set("") }).Children(func() {
					ui.Text(tab).Style(s.FontSize(13), s.FontWeight(s.Medium))
					ui.Show(func() bool { return p.unsaved(d, tab) }, func() {
						ui.Box().Label(tab+" has unsaved changes").Style(square(6), s.Radius(3), s.Background(colBlue))
					})
				})
			}
		})
		ui.DynamicOn(p.tab.Get, func(tab string) {
			gap := float32(24)
			if tab == tabProjects {
				gap = 28
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(gap), s.Padding(24, 0)).Children(func() {
				switch tab {
				case tabProfile:
					p.profileView(a, d)
				case tabMemory:
					p.memoryView(d)
				case tabProjects:
					p.projectsView(a, d)
				}
			})
		})
	})
}

// unsaved also follows busy, because a save replaces the plain saved values.
func (p *assistantEditor) unsaved(d *assistantDraft, tab string) bool {
	p.busy.Get()
	switch tab {
	case tabProfile:
		return d.instructions.Get() != d.profile.Instructions
	case tabMemory:
		return d.memory.Get() != d.savedMemory.Text
	}
	return false
}

func (p *assistantEditor) moreMenu(a *app) {
	open := ui.NewSignal(false)
	button := ui.ButtonBase().Label("More actions").Expanded(open).Style(square(28), s.Align(s.Center), s.Justify(s.Center), s.Radius(9), s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline), s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected)), s.When(open, s.Background(colSelected))).
		OnClick(func() { open.Set(!open.Peek()) }).Children(func() { iconView(iconMore, colText).Style(square(16)) })
	ui.PopoverBase(button, open, func(panel ui.Element) {
		panel.Style(stylePopover, s.Padding(5), s.Width(232))
		reload := "Reload"
		if d := p.draft.Peek(); d != nil && (d.instructions.Peek() != d.profile.Instructions || d.memory.Peek() != d.savedMemory.Text) {
			reload = "Discard changes and reload"
		}
		actionItem(reload, func() { open.Set(false); p.load(a) })
		actionItem("Remove assistant…", func() { open.Set(false); p.problem.Set(""); p.removing.Set(true) }).Style(s.TextColor(colRed), s.Hover(s.TextColor(colRed)))
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
}

// saveBar stands below the scrolled page while the shown tab has changes.
func (p *assistantEditor) saveBar(a *app) {
	ui.DynamicOn(p.draft.Get, func(d *assistantDraft) {
		if d == nil {
			return
		}
		ui.Show(func() bool { return p.unsaved(d, p.tab.Get()) }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8, 32, 24, 32), s.NoShrink(true)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.MaxWidth(settingsWidth), s.Height(52), s.Padding(0, 12, 0, 16), s.Gap(10), s.Align(s.Center), s.Radius(14), s.Background(colPopover), s.BorderWidth(1), s.BorderColor(colEdge), s.Shadow(s.BoxShadow{Y: 10, Blur: 30, Color: colShadow})).Children(func() {
					ui.Box().Style(square(8), s.Radius(4), s.Background(colBlue))
					ui.Text(func() string { return "Unsaved changes to " + p.tab.Get() }).Style(s.FontSize(13), s.FontWeight(s.Medium), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					settingButton("Revert", func() { p.revert(d) }).Disabled(p.busy)
					settingButton("Save changes", func() {
						if p.tab.Peek() == tabMemory {
							p.saveMemory(a, d)
						} else {
							p.saveProfile(a, d)
						}
					}).Disabled(p.busy).Style(stylePrimary)
				})
			})
		})
	})
}

func (p *assistantEditor) revert(d *assistantDraft) {
	if p.tab.Peek() == tabMemory {
		d.memory.Set(d.savedMemory.Text)
	} else {
		d.instructions.Set(d.profile.Instructions)
	}
	p.problem.Set("")
	p.status.Set("")
}

func (p *assistantEditor) textField(label, placeholder string, value *ui.Signal[string], height float32) {
	ui.TextArea(value).Placeholder(placeholder).OnChange(func() { p.status.Set("") }).Label(label).Disabled(p.busy).Style(styleAreaField, s.Height(height))
}

func (p *assistantEditor) profileView(a *app, d *assistantDraft) {
	if d.profileProblem != "" {
		assistantHint(d.profileProblem)
	} else {
		assistantSection("Instructions", nil, func() {
			if d.profile.Description != "" {
				assistantHint(d.profile.Description)
			}
			p.textField("Standing instructions", "How should this assistant work?", d.instructions, 320)
		})
	}
	detailList(func() {
		detailRow(func() {
			detailText("Model", "Main chat, from the next message")
			p.modelPicker(a)
		})
	})
}

func (p *assistantEditor) memoryView(d *assistantDraft) {
	if d.savedMemory.Problem != "" {
		assistantHint(d.savedMemory.Problem)
		return
	}
	if d.savedMemory.Revision == "" {
		assistantHint("Update this runtime to edit memory.")
		ui.Text(d.memory).Selectable()
		return
	}
	assistantSection(tabMemory, nil, func() {
		p.textField("Assistant memory", "What should this assistant remember?", d.memory, 520)
		ui.Row().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			ui.Text("MEMORY.md on "+p.owner).Style(s.FontSize(12), s.TextColor(colMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Text(func() string { return fmt.Sprintf("%d / 32,000 characters", utf8.RuneCountInString(d.memory.Get())) }).Style(s.FontSize(12), s.TextColor(colMuted))
		})
	})
}

// savedToggle shows a switch that returns to the saved state when a change is
// refused or could not start.
func (a *app) savedToggle(label string, op assistantOperation, now bool, saved func() bool, change func()) {
	on := ui.NewSignal(now)
	ui.Watch(op.busy.Get, func(busy, _ bool) {
		if !busy {
			on.Set(saved())
		}
	})
	a.toggle(label, on, func() {
		if !op.busy.Peek() {
			change()
		}
		if !op.busy.Peek() {
			on.Set(saved())
		}
	})
}

func (p *assistantEditor) projectsView(a *app, d *assistantDraft) {
	assistantSection("Projects", nil, func() {
		switch {
		case d.projectProblem != "":
			assistantHint(d.projectProblem)
		case len(d.projects) == 0:
			detailList(func() {
				detailRow(func() { assistantHint("No projects are registered on this runtime.") })
			})
		default:
			detailList(func() {
				for _, project := range d.projects {
					detailRow(func() {
						detailText(project.Name, p.place(a, d.places[project.ID]))
						a.savedToggle("Assign "+project.Name, p.assistantOperation, slices.Contains(d.assigned.Peek(), project.ID), func() bool { return slices.Contains(d.assigned.Peek(), project.ID) }, func() { p.changeProject(a, d, project.ID) })
					})
				}
			})
		}
	})
	p.responsibilitiesView(a, d)
	p.serversView(a)
}

func (p *assistantEditor) responsibilitiesView(a *app, d *assistantDraft) {
	var control func()
	if p.item.Host == "" {
		control = func() {
			settingButton("Open Automations", func() {
				a.settings.Set("")
				a.show(a.automations)
			})
		}
	}
	assistantSection("Responsibilities", control, func() {
		detailList(func() {
			ui.Dynamic(func() {
				active := d.active.Get()
				if len(active) == 0 {
					detailRow(func() { assistantHint("No active responsibilities") })
				}
				for _, r := range active {
					detailRow(func() {
						detailText(r.Objective, d.workspaceName(r.Workspace))
						ui.Text(lastTrigger(r, time.Now())).Style(s.FontSize(13), s.TextColor(colMuted), s.NoShrink(true))
					})
				}
			})
		})
	})
}

func (p *assistantEditor) place(a *app, workspace string) string {
	if rest, ok := strings.CutPrefix(workspace, a.back.home+"/"); ok && p.item.Host == "" {
		return "~/" + rest
	}
	return workspace
}

func (d *assistantDraft) workspaceName(workspace string) string {
	for id, place := range d.places {
		if place == workspace {
			return d.projectName(id)
		}
	}
	return filepath.Base(workspace)
}

func lastTrigger(r runtime.ResponsibilityItem, now time.Time) string {
	if len(r.Work) == 0 {
		return "No runs yet"
	}
	last := slices.MaxFunc(r.Work, func(x, y runtime.TriggerItem) int { return x.Triggered.Compare(y.Triggered) })
	if last.Live {
		return "Running now"
	}
	when := dateLabel(last.Triggered, now)
	if i := strings.LastIndex(when, " "); i >= 0 {
		when = when[:i] + " at" + when[i:]
	}
	when = strings.NewReplacer("Today", "today", "Yesterday", "yesterday").Replace(when)
	if last.Outcome == outcomeCompleted {
		return "Last run " + when
	}
	return "Last run " + strings.ReplaceAll(last.Outcome, "_", " ") + ", " + when
}

func (p *assistantEditor) avatarLook(d *assistantDraft) runtime.AvatarItem {
	look := runtime.AvatarItem{Shape: d.shape.Get(), Material: d.material.Get(), Color: strings.ToLower(d.color.Get())}
	look.Color = avatarHex(look)
	return look
}

func (p *assistantEditor) avatarButton(a *app) {
	open := p.picking
	button := ui.ButtonBase().Label("Edit avatar").Tooltip("Edit avatar").Expanded(open).Disabled(func() bool { return p.draft.Get() == nil }).
		Style(styleAvatarTile, square(72), s.Radius(18), s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected)), s.When(open, s.Background(colSelected))).
		OnClick(func() { p.problem.Set(""); open.Set(!open.Peek()) }).Children(func() {
		ui.Dynamic(func() {
			if d := p.draft.Get(); open.Get() && d != nil && d.shape.Get() != "custom" {
				avatarPreview(p.avatarLook(d), 52)
				return
			}
			look := p.item.Avatar
			if c := a.helpers[p.item.key()]; c != nil {
				look = c.look.Get()
			}
			ui.Image(avatarPicture(look)).Fit(ui.Contain).Style(square(52))
		})
		ui.Box().Style(s.Position(s.Absolute), s.Right(-4), s.Bottom(-4), square(24), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Background(colPopover), s.BorderWidth(1), s.BorderColor(colOutline)).Children(func() {
			iconView(iconPencil, colSecondary).Style(square(12))
		})
	})
	ui.PopoverBase(button, open, func(panel ui.Element) {
		d := p.draft.Peek()
		if d == nil {
			return
		}
		ui.OnCleanup(func() { p.resetAvatar(d) })
		panel.Label("Avatar").Style(stylePopover, s.Width(452), s.Padding(16), s.Gap(16))
		p.avatarView(a, d)
	}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 18})
}

func (p *assistantEditor) resetAvatar(d *assistantDraft) {
	d.shape.Set(d.avatar.Shape)
	d.material.Set(d.avatar.Material)
	d.color.Set(d.avatar.Color)
}

func (p *assistantEditor) avatarView(a *app, d *assistantDraft) {
	group := func(title string, gap float32, options func()) {
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colSecondary))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(gap)).Children(options)
		})
	}
	ui.Dynamic(func() {
		if d.avatar.Problem != "" {
			assistantHint(d.avatar.Problem)
		}
		if d.shape.Get() == "custom" {
			assistantHint("Choose a shape to replace the custom avatar when you save.")
		}
	})
	group("Shape", 4, func() {
		for _, shape := range runtime.AvatarShapes {
			chosen := func() bool { return d.shape.Get() == shape }
			ui.ButtonBase().Label("Shape "+shape).Tooltip(shape).Role(ui.RoleRadio).Checked(chosen).Disabled(p.busy).Style(square(56), s.Radius(12), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.BorderWidth(2), s.BorderColor(s.Transparent), s.Hover(s.Background(colOver)), s.When(chosen, s.Background(colPressed), s.BorderColor(colBlue))).OnClick(func() { d.shape.Set(shape) }).Children(func() {
				ui.Dynamic(func() {
					if pic := presetPicture(runtime.AvatarItem{Shape: shape, Color: d.color.Get()}); pic != nil {
						ui.Image(pic).Fit(ui.Contain).Style(square(38))
						return
					}
					ui.Text(strings.ReplaceAll(shape, "-", " ")).Style(s.FontSize(12), s.SingleLine(true)).TooltipTruncated()
				})
			})
		}
	})
	group("Material", 2, func() {
		for _, material := range runtime.AvatarMaterials {
			selected := func() bool { return d.material.Get() == material }
			ui.ButtonBase().Label("Material "+material).Role(ui.RoleRadio).Checked(selected).Disabled(p.busy).Style(stylePill, s.Padding(0, 10), s.When(selected, styleRowSelected)).OnClick(func() { d.material.Set(material) }).Children(func() {
				ui.Text(effortName(material)).Style(s.FontSize(13))
			})
		}
	})
	group("Color", 6, func() {
		for _, color := range []string{"#ff6a1a", "#f59e0b", "#10b981", "#14b8a6", "#3b82f6", "#a855f7", "#ec4899"} {
			selected := func() bool { return d.color.Get() == color }
			ui.ButtonBase().Label(color).Role(ui.RoleRadio).Checked(selected).Disabled(p.busy).Style(square(28), s.Radius(14), s.Padding(2), s.Cursor(s.CursorPointer), s.BorderWidth(2), s.BorderColor(s.Transparent), s.When(selected, s.BorderColor(colText))).OnClick(func() { d.color.Set(color) }).Children(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(10), s.Background(s.Hex(color)))
			})
		}
		ui.TextInput(d.color).Placeholder("#rrggbb").Label("Hex color").Style(styleField, s.Width(92), s.Height(28), s.Padding(0, 10), s.Margin(0, 0, 0, 6), s.Radius(9), s.BorderColor(colOutline), s.FontSize(13)).Disabled(p.busy)
	})
	assistantProblem(p.problem)
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8), s.Padding(14, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colEdge)).Children(func() {
		settingButton("Cancel", func() { p.picking.Set(false) })
		settingButton("Save avatar", func() { p.saveAvatar(a, d) }).Disabled(func() bool { return p.busy.Get() || d.shape.Get() == "custom" }).Style(stylePrimary)
	})
}
