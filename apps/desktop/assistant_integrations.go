package main

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (s assistantStore) integrations(ctx context.Context, action wire.ManageAction, value string) (runtime.IntegrationsView, error) {
	req := wire.ManageRequest{Action: action, Server: value}
	if action == wire.ManageAssignIntegration || action == wire.ManageUnassignIntegration {
		req.ID = s.id
	}
	if action == wire.ManageAddIntegration {
		req.Server, req.Definition = "", []byte(value)
	}
	if s.remote != nil {
		return managedView[runtime.IntegrationsView](ctx, s.remote, req)
	}
	rt, err := s.local.AssistantIntegrationManager()
	if err != nil {
		return runtime.IntegrationsView{}, err
	}
	if action == wire.ManageAddIntegration {
		return rt.AddIntegrationDefinition(ctx, req.Definition)
	}
	return rt.Integrations(ctx, integrationActions[action].local, value, req.ID)
}

var integrationActions = map[wire.ManageAction]struct{ local, success string }{
	wire.ManageIntegrations:        {"list", ""},
	wire.ManageAddIntegration:      {"", "Server added"},
	wire.ManageTestIntegration:     {"test", ""},
	wire.ManageRemoveIntegration:   {"remove", "Server removed"},
	wire.ManageAssignIntegration:   {"assign", "Server assigned"},
	wire.ManageUnassignIntegration: {"unassign", "Server unassigned"},
}

type integrationPanel struct {
	assistantOperation
	item assistant
	view *ui.Signal[*runtime.IntegrationsView]
}

func newIntegrationPanel(item assistant) *integrationPanel {
	return &integrationPanel{assistantOperation: newAssistantOperation(), item: item, view: ui.NewSignal[*runtime.IntegrationsView](nil)}
}

func (p *integrationPanel) act(a *app, action wire.ManageAction, value string) {
	p.perform(a, p.item, assistantAction{success: integrationActions[action].success}, func(ctx context.Context, store assistantStore) (func(), error) {
		view, err := store.integrations(ctx, action, value)
		return func() { p.view.Set(&view) }, err
	})
}

type serverID struct{ host, name string }

type serverRow struct {
	serverID
	owner, usedBy, access string
}

type runtimeServers struct {
	*integrationPanel
	ready              bool
	requested, applied int
}

type serverTest struct {
	assistantOperation
	tools *ui.Signal[*[]string]
}

type serverList struct {
	runtimes         map[string]*runtimeServers
	changed          *ui.Signal[int]
	tests            map[serverID]*serverTest
	adding, removing *ui.Signal[bool]
	preferred        string
	host             *ui.Signal[string]
	target           serverRow
}

func (a *app) integrationsPage() {
	l := &serverList{
		runtimes: map[string]*runtimeServers{}, changed: ui.NewSignal(0), tests: map[serverID]*serverTest{},
		adding: ui.NewSignal(false), removing: ui.NewSignal(false), preferred: a.serversHost,
		host: ui.NewSignal(""),
	}
	a.serversHost = ""
	l.runtime("")
	for _, h := range a.hosts.Peek() {
		l.runtime(h.address)
	}
	ui.Watch(func() string {
		var states strings.Builder
		for _, h := range a.hosts.Get() {
			fmt.Fprintf(&states, "%s %d\n", h.address, h.state.Get())
		}
		return states.String()
	}, func(_, _ string) { a.ui.Post(func() { l.sync(a) }) })
	rows := ui.NewMemoFunc(func() []serverRow { return l.rows(a) }, slices.Equal)
	a.addServerDialog(l)
	l.removeDialog(a)
	pageHeader("MCP servers", "Add server", func() { l.openAdd(a) })
	ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
		tableList(func() {
			tableHeader("Server", "Runs on", "Used by")
			ui.For(rows, func(r serverRow) serverID { return r.serverID }, func(r serverRow) { l.row(a, r) })
		})
	})
	ui.Dynamic(func() { l.notes(a, len(rows.Get())) })
}

func (l *serverList) runtime(address string) *runtimeServers {
	r := l.runtimes[address]
	if r == nil {
		r = &runtimeServers{integrationPanel: newIntegrationPanel(assistant{Host: address})}
		l.runtimes[address] = r
	}
	return r
}

func (l *serverList) sync(a *app) {
	if local := l.runtime(""); !local.ready {
		local.ready = true
		l.load(a, "")
	}
	added := false
	for _, h := range a.hosts.Peek() {
		added = added || l.runtimes[h.address] == nil
		r, ready := l.runtime(h.address), h.state.Peek() == hostReady
		if ready == r.ready {
			continue
		}
		r.ready = ready
		r.view.Set(nil)
		r.problem.Set("")
		maps.DeleteFunc(l.tests, func(id serverID, _ *serverTest) bool { return id.host == h.address })
		if ready {
			l.load(a, h.address)
		}
	}
	if added {
		l.changed.Set(l.changed.Peek() + 1)
	}
}

func (l *serverList) next(address string) int {
	r := l.runtime(address)
	r.requested++
	return r.requested
}

func (l *serverList) apply(address string, request int, view runtime.IntegrationsView) {
	r := l.runtime(address)
	if request <= r.applied {
		return
	}
	r.applied = request
	r.problem.Set("")
	r.view.Set(&view)
}

func (l *serverList) load(a *app, address string) {
	request := l.next(address)
	l.runtime(address).perform(a, assistant{Host: address}, assistantAction{}, func(ctx context.Context, store assistantStore) (func(), error) {
		view, err := store.integrations(ctx, wire.ManageIntegrations, "")
		return func() { l.apply(address, request, view) }, err
	})
}

func (l *serverList) addresses(a *app) []string {
	l.changed.Get()
	addresses := []string{""}
	for _, h := range a.hosts.Get() {
		if l.runtimes[h.address] != nil {
			addresses = append(addresses, h.address)
		}
	}
	return addresses
}

func (l *serverList) rows(a *app) []serverRow {
	names := map[serverID]string{}
	for _, x := range a.assistants.Get() {
		names[serverID{x.Host, x.ID}] = x.Name
	}
	rows := []serverRow{}
	for _, address := range l.addresses(a) {
		if h := a.host(address); h != nil && h.state.Get() != hostReady {
			continue
		}
		view := l.runtimes[address].view.Get()
		if view == nil {
			continue
		}
		owner := a.assistantOwner(assistant{Host: address})
		for _, server := range view.Servers {
			known := []string{}
			for _, id := range server.AssistantIDs {
				if name, ok := names[serverID{address, id}]; ok {
					known = append(known, name)
				}
			}
			usedBy, access := serverUsers(known, len(server.AssistantIDs))
			rows = append(rows, serverRow{serverID{address, server.Name}, owner, usedBy, access})
		}
	}
	slices.SortStableFunc(rows, func(x, y serverRow) int { return compareNames(x.name, y.name) })
	return rows
}

func serverUsers(known []string, total int) (usedBy, access string) {
	if total == 0 {
		return "", ""
	}
	var who string
	switch {
	case len(known) < total && total == 1:
		usedBy, who = "1 assistant", "1 assistant"
	case len(known) < total:
		usedBy = fmt.Sprintf("%d assistants", total)
		who = usedBy
	default:
		slices.SortFunc(known, compareNames)
		usedBy, who = strings.Join(known, ", "), known[0]
		if last := len(known) - 1; last > 0 {
			who = strings.Join(known[:last], ", ") + " and " + known[last]
		}
	}
	return usedBy, who + " will lose access."
}

func compareNames(x, y string) int {
	return cmp.Or(cmp.Compare(strings.ToLower(x), strings.ToLower(y)), cmp.Compare(x, y))
}

func (l *serverList) notes(a *app, rows int) {
	answered := true
	problem := func(address, title string) {
		r := l.runtimes[address]
		answered = answered && r.view.Get() != nil
		if r.problem.Get() != "" {
			noteLine(func() string { return title + ": " + r.problem.Get() }, colMuted)
		}
	}
	l.changed.Get()
	problem("", "This Mac")
	for _, h := range a.hosts.Get() {
		if l.runtimes[h.address] == nil {
			answered = false
			continue
		}
		title := h.title()
		switch h.state.Get() {
		case hostReady:
			problem(h.address, title)
			continue
		case hostOffline:
			noteLine(func() string { return title + " is offline. Its servers show when it’s back." }, colMuted)
		case hostLocked:
			noteLine(func() string { return "Allow access to " + title + " in Hosts to see its servers." }, colMuted)
		default:
			noteLine(func() string { return title + " is connecting…" }, colMuted)
		}
		answered = false
	}
	if answered && rows == 0 {
		emptyState("No servers yet")
	}
}

func (l *serverList) test(id serverID) *serverTest {
	t := l.tests[id]
	if t == nil {
		t = &serverTest{assistantOperation: newAssistantOperation(), tools: ui.NewSignal[*[]string](nil)}
		l.tests[id] = t
	}
	return t
}

func (l *serverList) runTest(a *app, id serverID) {
	t := l.test(id)
	if t.busy.Peek() {
		return
	}
	t.tools.Set(nil)
	t.perform(a, assistant{Host: id.host}, assistantAction{testServer: true}, func(ctx context.Context, store assistantStore) (func(), error) {
		view, err := store.integrations(ctx, wire.ManageTestIntegration, id.name)
		return func() { t.tools.Set(&view.Tools) }, err
	})
}

func (l *serverList) row(a *app, r serverRow) {
	t := l.test(r.serverID)
	ui.Column().Style(s.Width(s.Fill), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinHeight(39), s.Gap(12), s.Align(s.Center)).Children(func() {
			tableCells(func() {
				ui.Text(r.name).TooltipTruncated().Style(s.FontSize(14), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				ui.Dynamic(func() { testState(t) })
			}, func() { cellText(r.owner) }, func() {
				if r.usedBy == "" {
					cellText("Not used").Style(s.TextColor(colMuted))
					return
				}
				cellText(r.usedBy)
			}, func() { l.menu(a, r, t) })
		})
		ui.Dynamic(func() {
			about := ""
			if tools := t.tools.Get(); tools != nil {
				about = strings.Join(*tools, ", ")
			} else if !t.busy.Get() {
				about = testFailure(t.problem.Get())
			}
			if about != "" {
				ui.Text(about).Selectable().Style(s.FontSize(13), s.LineHeight(1.4), s.TextColor(colMuted), s.Padding(0, 0, 10, 0))
			}
		})
	})
}

func testFailure(reason string) string {
	reason = strings.TrimPrefix(reason, "the MCP server is unavailable: ")
	reason = strings.TrimSuffix(reason, "; it is not started again in this run")
	if reason == "" {
		return ""
	}
	first, size := utf8.DecodeRuneInString(reason)
	reason = string(unicode.ToUpper(first)) + reason[size:]
	if last, _ := utf8.DecodeLastRuneInString(reason); !strings.ContainsRune(".!?…", last) {
		reason += "."
	}
	return reason
}

func testState(t *serverTest) {
	text := func(label string, color s.Color) {
		ui.Text(label).Style(s.FontSize(13), s.TextColor(color), s.NoShrink(true))
	}
	switch {
	case t.busy.Get():
		ui.Row().Style(s.Gap(6), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			ui.Spinner().Style(square(14))
			text("Testing…", colMuted)
		})
	case t.problem.Get() != "":
		text("Test failed", colRed)
	case t.tools.Get() != nil:
		ui.Row().Style(s.Gap(5), s.NoShrink(true), s.Align(s.Center)).Children(func() {
			iconView(iconCheck, colGreen).Style(square(14))
			if n := len(*t.tools.Get()); n == 1 {
				text("1 tool", colGreen)
			} else {
				text(fmt.Sprintf("%d tools", n), colGreen)
			}
		})
	}
}

func (l *serverList) menu(a *app, r serverRow, t *serverTest) {
	open := ui.NewSignal(false)
	label := "More actions for " + r.name + " on " + r.owner
	button := ui.ButtonBase().Label(label).Expanded(open).Style(square(28), s.Align(s.Center), s.Justify(s.Center), s.Radius(8), s.Cursor(s.CursorPointer), s.Hover(s.Background(colHover)), s.When(open, s.Background(colHover))).
		OnClick(func() { open.Set(!open.Peek()) }).Children(func() { iconView(iconMore, colMuted).Style(square(16)) })
	ui.PopoverBase(button, open, func(panel ui.Element) {
		panel.Style(stylePopover, s.Padding(5), s.Width(180))
		actionItem("Test", func() { open.Set(false); l.runTest(a, r.serverID) }).Disabled(t.busy)
		actionItem("Remove…", func() { open.Set(false); l.target = r; l.removing.Set(true) }).Style(s.TextColor(colRed), s.Hover(s.TextColor(colRed)))
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
}

func (l *serverList) openAdd(a *app) {
	l.host.Set("")
	if a.host(l.preferred) != nil {
		l.host.Set(l.preferred)
	}
	l.adding.Set(true)
}

const uncertainServerChange = "Could not confirm the change. Check the list before trying again. "

func (l *serverList) removeDialog(a *app) {
	ui.DialogBase(l.removing, func(backdrop, panel ui.Element) {
		op := newAssistantOperation()
		target := l.target
		active := true
		ui.OnCleanup(func() { active = false })
		remove := func() {
			request := l.next(target.host)
			action := assistantAction{success: integrationActions[wire.ManageRemoveIntegration].success, uncertain: uncertainServerChange, failed: func() { l.load(a, target.host) }}
			op.perform(a, assistant{Host: target.host}, action, func(ctx context.Context, store assistantStore) (func(), error) {
				view, err := store.integrations(ctx, wire.ManageRemoveIntegration, target.name)
				return func() {
					delete(l.tests, target.serverID)
					l.apply(target.host, request, view)
					if active {
						l.removing.Set(false)
					}
				}, err
			})
		}
		title := "Remove " + target.name + " from " + target.owner + "?"
		backdrop.Style(styleDialogScrim, s.Padding(20, 20, 230, sidebarWidth+20))
		panel.Label(title).Style(stylePopover, styleDialog, s.MaxWidth(400)).Children(func() {
			dialogTitle(title)
			if target.access != "" {
				ui.Text(target.access).Style(s.FontSize(13), s.LineHeight(1.4), s.TextColor(colMuted), s.Margin(4, 0, 0, 0))
			}
			dialogProblem(op.problem)
			dialogActions(op.busy, func() {
				settingButton("Cancel", func() { l.removing.Set(false) }).Disabled(op.busy)
				settingButton("Remove server", remove).Disabled(op.busy).Style(s.TextColor(colRed))
			})
		})
	})
}

// serversView only assigns servers. Settings → MCP servers owns registrations,
// which every assistant of the runtime shares.
func (p *assistantEditor) serversView(a *app) {
	panel := newIntegrationPanel(p.item)
	a.ui.Post(func() { panel.act(a, wire.ManageIntegrations, "") })
	manage := func() {
		settingButton("Manage servers", func() {
			a.serversHost = p.item.Host
			a.openSettings("integrations")
		})
	}
	assistantSection("MCP servers", manage, func() {
		assistantProblem(panel.problem)
		ui.DynamicOn(panel.view.Get, func(view *runtime.IntegrationsView) {
			detailList(func() {
				if view == nil {
					detailRow(func() {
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
					detailRow(func() { assistantHint("No MCP servers added on " + p.owner + ".") })
				}
				for _, server := range view.Servers {
					detailRow(func() { p.serverRow(a, panel, server) })
				}
			})
		})
	})
}

func (p *assistantEditor) serverRow(a *app, panel *integrationPanel, server runtime.IntegrationServerView) {
	assigned := slices.Contains(server.AssistantIDs, p.item.ID)
	detailText(server.Name, "")
	a.savedToggle("Assign "+server.Name, panel.assistantOperation, assigned, func() bool { return assigned }, func() {
		action := wire.ManageAssignIntegration
		if assigned {
			action = wire.ManageUnassignIntegration
		}
		panel.act(a, action, server.Name)
	})
}
