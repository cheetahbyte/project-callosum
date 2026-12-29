package main

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/mcp"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (s assistantStore) integrations(ctx context.Context, action wire.ManageAction, value string) (runtime.IntegrationsView, error) {
	req := wire.ManageRequest{Action: action, Server: value}
	if action == wire.ManageAssignIntegration || action == wire.ManageUnassignIntegration {
		req.ID = s.id
	}
	if s.remote != nil {
		if action == wire.ManageAddIntegration {
			raw, err := mcp.DefinitionForUpload(value)
			if err != nil {
				return runtime.IntegrationsView{}, err
			}
			req.Server, req.Definition = "", raw
		}
		return managedView[runtime.IntegrationsView](ctx, s.remote, req)
	}
	rt, err := s.local.AssistantIntegrationManager()
	if err != nil {
		return runtime.IntegrationsView{}, err
	}
	return rt.Integrations(ctx, integrationActions[action].local, value, req.ID)
}

var integrationActions = map[wire.ManageAction]struct{ local, progress, success string }{
	wire.ManageIntegrations:        {"list", "Loading servers…", ""},
	wire.ManageAddIntegration:      {"add", "Registering server…", "Server registered"},
	wire.ManageTestIntegration:     {"test", "Testing server…", "Test complete"},
	wire.ManageRemoveIntegration:   {"remove", "Removing server…", "Server removed"},
	wire.ManageAssignIntegration:   {"assign", "Assigning server…", "Server assigned"},
	wire.ManageUnassignIntegration: {"unassign", "Unassigning server…", "Server unassigned"},
}

type integrationPanel struct {
	assistantOperation
	item                           assistant
	view                           *ui.Signal[*runtime.IntegrationsView]
	progress, path, remove, tested *ui.Signal[string]
}

func (a *app) integrationsPage() {
	host := ui.NewSignal(a.serversHost)
	a.serversHost = ""
	op := newAssistantOperation()
	ui.Column().Style(s.Width(s.Fill), s.Gap(16), s.Padding(20, 0)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
			assistantHint("Runtime")
			a.runtimePicker("Integration runtime", host, op)
		})
		ui.DynamicOn(host.Get, func(address string) { a.integrationPanel(assistant{Host: address}, op) })
	})
}

func (a *app) integrationPanel(item assistant, op assistantOperation) {
	p := &integrationPanel{
		assistantOperation: op, item: item, view: ui.NewSignal[*runtime.IntegrationsView](nil),
		progress: ui.NewSignal(""), path: ui.NewSignal(""), remove: ui.NewSignal(""), tested: ui.NewSignal(""),
	}
	reload := func() { p.act(a, wire.ManageIntegrations, "") }
	a.ui.Post(reload)
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Text("Registered servers").Style(s.Grow(1), s.FontSize(15), s.FontWeight(s.Medium))
		settingButton("Refresh servers", reload).Disabled(p.busy)
		settingButton("Add server…", func() { p.pick(a) }).Disabled(p.busy)
	})
	assistantHint("Register only trusted programs. Test starts the server on this runtime and lists its tools. Assigned servers can run during chat.")
	ui.Show(p.busy, func() { ui.Text(p.progress).Style(s.TextColor(colMuted), s.FontSize(13)) })
	ui.Show(func() bool { return p.problem.Get() != "" }, func() { ui.Text(p.problem).Selectable().Style(s.TextColor(colRed), s.FontSize(13)) })
	ui.Show(func() bool { return p.status.Get() != "" }, func() { ui.Text(p.status).Style(s.TextColor(colGreen), s.FontSize(13)) })
	ui.Dynamic(func() {
		path := p.path.Get()
		if path == "" {
			return
		}
		note := "Keep this file in place. If it changes, register it again."
		if item.Host != "" {
			note = "Send a private copy, including any embedded credentials, to " + a.assistantOwner(item) + " (" + item.Host + "). Command paths must work there."
		}
		settingRow(filepath.Base(path), note, func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				settingButton("Cancel", func() { p.path.Set("") }).Disabled(p.busy)
				settingButton("Register server", func() { p.act(a, wire.ManageAddIntegration, path) }).Disabled(p.busy)
			})
		})
	})
	ui.DynamicOn(p.view.Get, func(view *runtime.IntegrationsView) {
		if view == nil {
			return
		}
		if len(view.Servers) == 0 {
			assistantHint("No MCP servers registered on this runtime.")
			return
		}
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			for _, server := range view.Servers {
				p.row(a, server)
			}
		})
		if p.tested.Peek() != "" {
			tools := strings.Join(view.Tools, ", ")
			if tools == "" {
				tools = "No tools reported"
			}
			ui.Text("Tools from "+p.tested.Peek()).Style(s.FontSize(14), s.FontWeight(s.Medium))
			ui.Text(tools).Selectable().Style(s.FontSize(13), s.LineHeight(1.4), s.TextColor(colMuted))
		}
	})
}

func (a *app) bindDefinitionPicker(win *mygo.Window) {
	a.chooseDefinition = func(done func(string, error)) {
		go func() {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, ButtonLabel: "Choose definition"})
			win.Update(func() {
				if err != nil {
					done("", err)
				} else if len(paths) == 1 {
					done(paths[0], nil)
				}
			})
		}()
	}
}

func (p *integrationPanel) pick(a *app) {
	if a.chooseDefinition == nil {
		p.problem.Set("File selection is unavailable in this preview.")
		return
	}
	a.chooseDefinition(func(path string, err error) {
		p.problem.Set("")
		p.status.Set("")
		p.remove.Set("")
		p.path.Set(path)
		if err != nil {
			p.problem.Set("Could not choose a definition. " + err.Error())
		}
	})
}

func (p *integrationPanel) act(a *app, action wire.ManageAction, value string) {
	if p.busy.Peek() {
		return
	}
	op := integrationActions[action]
	p.progress.Set(op.progress)
	p.remove.Set("")
	p.perform(a, p.item, assistantAction{success: op.success, testServer: action == wire.ManageTestIntegration}, func(ctx context.Context, store assistantStore) (func(), error) {
		view, err := store.integrations(ctx, action, value)
		return func() {
			p.path.Set("")
			p.tested.Set("")
			if action == wire.ManageTestIntegration {
				p.tested.Set(value)
			}
			p.view.Set(&view)
		}, err
	})
}

func (p *integrationPanel) row(a *app, server runtime.IntegrationServerView) {
	name := server.Name
	about := fmt.Sprintf("%d assistants", len(server.AssistantIDs))
	if len(server.AssistantIDs) == 1 {
		about = "1 assistant"
	}
	settingRow(name, about, func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			overviewButton("Test", "Test "+name, func() { p.act(a, wire.ManageTestIntegration, name) }).Disabled(p.busy)
			overviewButton("Remove…", "Remove "+name, func() { p.path.Set(""); p.remove.Set(name) }).Disabled(p.busy)
		})
	})
	ui.Dynamic(func() {
		if p.remove.Get() != name {
			return
		}
		owner := a.assistantOwner(p.item)
		ui.Column().Style(s.Width(s.Fill), s.Gap(10), s.Padding(0, 0, 16, 0)).Children(func() {
			assistantHint("Remove " + name + " from " + owner + "? All assistants on this runtime will lose access.")
			ui.Row().Style(s.Gap(8)).Children(func() {
				settingButton("Cancel", func() { p.remove.Set("") })
				settingButton("Remove server", func() { p.act(a, wire.ManageRemoveIntegration, name) }).Style(s.TextColor(colRed))
			})
		})
	})
}

// serversView only assigns servers. Settings → MCP servers owns registrations,
// which every assistant of the runtime shares.
func (p *assistantEditor) serversView(a *app) {
	panel := &integrationPanel{
		assistantOperation: newAssistantOperation(), item: p.item, view: ui.NewSignal[*runtime.IntegrationsView](nil),
		progress: ui.NewSignal(""), path: ui.NewSignal(""), remove: ui.NewSignal(""), tested: ui.NewSignal(""),
	}
	a.ui.Post(func() { panel.act(a, wire.ManageIntegrations, "") })
	manage := func() {
		settingButton("Manage servers", func() {
			a.serversHost = p.item.Host
			a.openSettings("integrations")
		})
	}
	assistantSection("MCP servers", "Servers registered on "+p.owner+". An enabled server can run during chats.", manage, func() {
		assistantProblem(panel.problem)
		ui.DynamicOn(panel.view.Get, func(view *runtime.IntegrationsView) {
			ui.Column().Style(styleCard).Children(func() {
				if view == nil {
					cardRow(true, func() {
						ui.Text(func() string {
							if panel.problem.Get() != "" {
								return "Servers are unavailable"
							}
							return "Loading servers…"
						}).Style(s.FontSize(13), s.TextColor(colMuted))
					})
					return
				}
				if len(view.Servers) == 0 {
					cardRow(true, func() { assistantHint("No MCP servers registered on this runtime.") })
				}
				for i, server := range view.Servers {
					cardRow(i == 0, func() { p.serverRow(a, panel, server) })
				}
			})
		})
	})
}

func (p *assistantEditor) serverRow(a *app, panel *integrationPanel, server runtime.IntegrationServerView) {
	assigned := slices.Contains(server.AssistantIDs, p.item.ID)
	iconView(iconServer, colMuted).Style(square(16))
	cardText(server.Name, serverUse(len(server.AssistantIDs), assigned))
	a.savedToggle("Assign "+server.Name, panel.assistantOperation, assigned, func() bool { return assigned }, func() {
		action := wire.ManageAssignIntegration
		if assigned {
			action = wire.ManageUnassignIntegration
		}
		panel.act(a, action, server.Name)
	})
}

func serverUse(assistants int, here bool) string {
	prefix := "Used by"
	if here {
		assistants--
		prefix = "Also used by"
	}
	switch {
	case assistants == 1:
		return prefix + " 1 other assistant"
	case assistants > 1:
		return fmt.Sprintf("%s %d other assistants", prefix, assistants)
	case here:
		return "Not used by other assistants"
	}
	return "Not used by any assistant"
}
