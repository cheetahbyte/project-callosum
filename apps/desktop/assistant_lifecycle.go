package main

import (
	"context"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a *app) runtimePicker(label string, host *ui.Signal[string], op assistantOperation) {
	open := ui.NewSignal(false)
	button := ui.ButtonBase().Label(label).Disabled(op.busy).Style(stylePill, s.BorderWidth(1), s.BorderColor(colOutline)).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
		ui.Text(func() string { return a.assistantOwner(assistant{Host: host.Get()}) }).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(205))
		iconView(iconForward, colMuted).Style(square(12), s.Rotate(90))
	})
	ui.PopoverBase(button, open, func(panel ui.Element) {
		panel.Style(stylePopover, s.Width(252))
		ui.Dynamic(func() {
			pick := func(address string) { open.Set(false); op.problem.Set(""); host.Set(address) }
			menuItem("This Mac", host.Get() == "", func() { pick("") })
			for _, h := range a.hosts.Get() {
				menuItem(h.title(), host.Get() == h.address, func() { pick(h.address) }).Tooltip(h.address)
			}
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
}

func (a *app) newAssistantDialog(adding *ui.Signal[bool]) {
	ui.DialogBase(adding, func(backdrop, panel ui.Element) {
		op := newAssistantOperation()
		name, host := ui.NewSignal(""), ui.NewSignal("")
		active := true
		ui.OnCleanup(func() { active = false })
		create := func() {
			value, address := name.Peek(), host.Peek()
			if strings.TrimSpace(value) == "" {
				return
			}
			op.perform(a, assistant{Host: address}, assistantAction{success: "Assistant created"}, func(ctx context.Context, store assistantStore) (func(), error) {
				detail, err := store.create(ctx, value)
				return func() {
					if address != "" && a.host(address) == nil {
						return
					}
					item := assistant{AssistantItem: detail.Assistant, Host: address}
					c := a.assistantChat(item)
					a.refreshChatAvatar(c)
					if active {
						a.configureAssistant(item)
					}
				}, err
			})
		}
		backdrop.Style(styleDialogScrim)
		panel.Label("New assistant").Style(stylePopover, s.Width(s.Fill), s.MaxWidth(440), s.Padding(22), s.Gap(18), s.TextColor(colText)).Children(func() {
			ui.Text("New assistant").Style(s.FontSize(17), s.FontWeight(s.Medium))
			field := func(title string, control func()) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(title).Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colSecondary))
					control()
				})
			}
			field("Name", func() {
				ui.TextInput(name).OnSubmit(create).OnChange(func() { op.problem.Set("") }).Label("Assistant name").Disabled(op.busy).Style(styleField, s.Width(s.Fill), s.Height(34), s.Padding(0, 11), s.Radius(9), s.FontSize(14), s.Focused(s.BorderColor(colBlue))).Focus()
			})
			field("Lives on", func() {
				ui.Column().Style(styleCard, s.BorderColor(colEdge)).Children(func() {
					place := func(first bool, address, title, about string) {
						chosen := func() bool { return host.Get() == address }
						cardRow(first, func() {
							iconView(iconServer, colMuted).Style(square(16))
							cardText(title, about)
							ui.Show(chosen, func() { iconView(iconCheck, colLink).Style(square(16)) })
						}).Label("Lives on "+title).Tooltip(address).Role(ui.RoleRadio).Checked(chosen).Focusable().Disabled(op.busy).Style(s.BorderColor(colEdge), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver))).OnClick(func() { op.problem.Set(""); host.Set(address) })
					}
					place(true, "", "This Mac", "Works while this Mac is awake")
					ui.Dynamic(func() {
						for _, h := range a.hosts.Get() {
							place(false, h.address, h.title(), "Paired host")
						}
					})
				})
				assistantHint("You can’t move an assistant to another runtime later.")
			})
			assistantProblem(op.problem)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8)).Children(func() {
				ui.Show(op.busy, func() { ui.Spinner().Style(square(14)) })
				settingButton("Cancel", func() { adding.Set(false) }).Disabled(op.busy)
				settingButton("Create assistant", create).Disabled(func() bool { return op.busy.Get() || strings.TrimSpace(name.Get()) == "" }).Style(stylePrimary)
			})
		})
	})
}

func (s assistantStore) create(ctx context.Context, name string) (runtime.AssistantDetailView, error) {
	if s.remote != nil {
		return managedView[runtime.AssistantDetailView](ctx, s.remote, wire.ManageRequest{Action: wire.ManageCreate, Name: name})
	}
	created, err := s.local.CreateAssistant(ctx, name)
	if err != nil {
		return runtime.AssistantDetailView{}, err
	}
	return s.local.ReadAssistantByID(ctx, created.ID)
}

func (p *assistantEditor) removeDialog(a *app) {
	ui.DialogBase(p.removing, func(backdrop, panel ui.Element) {
		d := p.draft.Peek()
		blocked := func() bool { return d != nil && len(d.assigned.Get())+len(d.active.Get()) > 0 }
		backdrop.Style(styleDialogScrim)
		panel.Label("Remove assistant").Style(stylePopover, s.Width(s.Fill), s.MaxWidth(480), s.Padding(22), s.Gap(20), s.TextColor(colText)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Start)).Children(func() {
				ui.Image(avatarPicture(p.item.Avatar)).Fit(ui.Contain).Style(square(40))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
					ui.Text("Remove "+p.item.Name+" from "+p.owner+"?").Style(s.FontSize(17), s.FontWeight(s.Medium))
					assistantHint("Its notes and history are kept, but the name stays reserved and " + p.item.Name + " can’t be restored.")
				})
			})
			ui.Show(blocked, func() { p.blockers(a, d) })
			assistantProblem(p.problem)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Gap(8)).Children(func() {
				ui.Show(p.busy, func() { ui.Spinner().Style(square(14)) })
				settingButton("Cancel", func() { p.removing.Set(false) })
				disabled := func() bool { return p.busy.Get() || blocked() }
				settingButton("Remove assistant", func() { p.archive(a) }).Disabled(disabled).Style(s.TextColor(colRed), s.When(disabled, s.TextColor(colFaint)))
			})
		})
	})
}

func (p *assistantEditor) blockers(a *app, d *assistantDraft) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text("Finish these first").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colSecondary))
		ui.Column().Style(styleCard, s.BorderColor(colEdge), s.MaxHeight(280)).Children(func() {
			ui.ScrollView().Style(s.Width(s.Fill), s.MinHeight(0)).Children(func() {
				ui.Dynamic(func() {
					first := true
					row := func(glyph *icon, title, about, action string, run func()) {
						cardRow(first, func() {
							iconView(glyph, colMuted).Style(square(16))
							cardText(title, about)
							settingButton(action, run).Label(action + " " + title).Disabled(p.busy)
						}).Style(s.BorderColor(colEdge))
						first = false
					}
					for _, id := range d.assigned.Get() {
						row(iconFolder, d.projectName(id), "Still assigned", "Unassign", func() { p.changeProject(a, d, id) })
					}
					for _, r := range d.active.Get() {
						row(iconTarget, r.Objective, "Active responsibility", "End", func() { p.endResponsibility(a, d, r.ID) })
					}
				})
			})
		})
	})
}

func (d *assistantDraft) projectName(id string) string {
	if i := slices.IndexFunc(d.projects, func(x runtime.ProjectItem) bool { return x.ID == id }); i >= 0 {
		return d.projects[i].Name
	}
	return id
}

func (p *assistantEditor) archive(a *app) {
	p.run(a, "Assistant archived", func(ctx context.Context, s assistantStore) (func(), error) {
		var err error
		if s.local != nil {
			_, err = s.local.RemoveAssistantByID(ctx, s.id)
		} else {
			_, err = s.remote.ManageAssistants(ctx, wire.ManageRequest{Action: wire.ManageRemove, ID: s.id})
		}
		return func() {
			if a.editingAssistant.Peek() == p {
				a.editingAssistant.Set(nil)
			}
			a.dropAssistant(p.item)
		}, err
	})
}

func (a *app) dropAssistant(item assistant) {
	key := item.key()
	c := a.helpers[key]
	a.assistants.Set(slices.DeleteFunc(slices.Clone(a.assistants.Peek()), func(x assistant) bool { return x.key() == key }))
	if c != nil {
		a.refreshChatAvatar(c)
		if a.menu.chat == c {
			a.menu.chat = nil
		}
		if a.current.Peek() == c {
			a.newChat()
		}
		before := a.position.Peek()
		pos := before
		for _, entry := range a.history[:before] {
			if entry == c {
				pos--
			}
		}
		a.history = slices.DeleteFunc(a.history, func(entry *chat) bool { return entry == c })
		a.position.Set(pos)
		delete(a.helpers, key)
		if f := a.faces[key]; f != nil {
			f.retire()
			delete(a.faces, key)
		}
	}
	delete(a.cfg.AssistantModels, key)
	delete(a.cfg.Seen, key)
	if a.menu.assistant.Peek() == key {
		a.menu.assistant.Set("")
	}
	a.saveMenuBar()
}
