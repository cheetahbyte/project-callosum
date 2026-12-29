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

func (a *app) newAssistantForm() {
	adding := ui.NewSignal(false)
	ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Padding(20, 0, 0, 0)).Children(func() {
		ui.Show(adding, func() {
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
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.TextInput(name).Placeholder("Assistant name").OnSubmit(create).OnChange(func() { op.problem.Set("") }).Label("Assistant name").Disabled(op.busy).Style(styleField, s.Height(32), s.Grow(1), s.MinWidth(0), s.FontSize(13)).Focus()
				a.runtimePicker("Assistant runtime", host, op)
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(func() string {
					if host.Get() == "" {
						return "Stored on this Mac"
					}
					return host.Get()
				}).Style(styleRowText, s.FontSize(12), s.TextColor(colMuted))
				ui.Show(op.busy, func() { ui.Spinner().Style(square(14)) })
				settingButton("Cancel", func() { adding.Set(false) }).Disabled(op.busy)
				settingButton("Create assistant", create).Disabled(func() bool { return op.busy.Get() || strings.TrimSpace(name.Get()) == "" }).Style(s.TextColor(colLink))
			})
			ui.Show(func() bool { return op.problem.Get() != "" }, func() { ui.Text(op.problem).Selectable().Style(s.TextColor(colRed), s.FontSize(13)) })
		}, func() { settingButton("New assistant", func() { adding.Set(true) }).Style(s.AlignSelf(s.Start)) })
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

func (p *assistantEditor) removal(a *app, asked *ui.Signal[bool]) {
	ui.Show(asked, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Padding(0, 0, 20, 0)).Children(func() {
			ui.Text("Remove "+p.item.Name+" from "+p.owner+"?").Style(s.FontSize(15), s.FontWeight(s.Medium))
			assistantHint("Archiving keeps notes and history. The name stays reserved and this assistant cannot be restored.")
			ui.Row().Style(s.Gap(8)).Children(func() {
				settingButton("Cancel", func() { asked.Set(false) })
				settingButton("Archive assistant", func() { asked.Set(false); p.archive(a) }).Style(s.TextColor(colRed))
			})
		})
	})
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
