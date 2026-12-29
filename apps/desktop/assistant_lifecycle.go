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
		panel.Label("New assistant").Style(stylePopover, styleDialog, s.MaxWidth(440)).Children(func() {
			dialogTitle("New assistant")
			formField("Name", func() {
				ui.TextInput(name).OnSubmit(create).OnChange(func() { op.problem.Set("") }).Label("Assistant name").Disabled(op.busy).Style(styleField, s.Width(s.Fill), s.Height(34), s.Padding(0, 11), s.Radius(9), s.FontSize(14), s.Focused(s.BorderColor(colBlue))).Focus()
			})
			formField("Lives on", func() { a.runtimeChoices("Lives on", host, op) })
			dialogNote("This can’t be changed later.")
			dialogProblem(op.problem)
			dialogActions(op.busy, func() {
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
		backdrop.Style(styleDialogScrim, s.Padding(20, 20, 156, sidebarWidth+20))
		panel.Label("Remove assistant").Style(stylePopover, styleDialog, s.MaxWidth(480)).Children(func() {
			dialogTitle("Remove " + p.item.Name + " from " + p.owner + "?")
			ui.Text("Its notes and history are kept, but the name stays reserved and "+p.item.Name+" can’t be restored.").Style(s.FontSize(13), s.LineHeight(1.4), s.TextColor(colMuted), s.Margin(4, 0, 0, 0))
			ui.Show(blocked, func() { p.blockers(a, d) })
			dialogProblem(p.problem)
			dialogActions(p.busy, func() {
				settingButton("Cancel", func() { p.removing.Set(false) })
				disabled := func() bool { return p.busy.Get() || blocked() }
				settingButton("Remove assistant", func() { p.archive(a) }).Disabled(disabled).Style(s.TextColor(colRed), s.When(disabled, s.TextColor(colFaint), s.BorderColor(colEdge))).DimDisabled(false)
			})
		})
	})
}

func (p *assistantEditor) blockers(a *app, d *assistantDraft) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Margin(20, 0, 0, 0)).Children(func() {
		ui.Text("Finish these first").Style(s.FontSize(13), s.FontWeight(s.Medium), s.TextColor(colSecondary))
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(280), s.MinHeight(0)).Children(func() {
			detailList(func() {
				ui.Dynamic(func() {
					row := func(title, about, action string, run func()) {
						detailRow(func() {
							detailText(title, about)
							settingButton(action, run).Label(action + " " + title).Disabled(p.busy)
						}).Style(s.BorderColor(colEdge))
					}
					for _, id := range d.assigned.Get() {
						row(d.projectName(id), "Project", "Unassign", func() { p.changeProject(a, d, id) })
					}
					for _, r := range d.active.Get() {
						row(r.Objective, "Responsibility", "End", func() { p.endResponsibility(a, d, r.ID) })
					}
				})
			}).Style(s.BorderColor(colEdge))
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
