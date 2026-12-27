package main

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// destinationPicker chooses first the runtime a chat lives on, then where its
// tools act. Only the Computers of the chosen runtime are offered.
type destinationPicker struct {
	app       *app
	open      *ui.Signal[bool]
	value     func() destination
	set       func(destination)
	localOnly bool // the chat works in a checkout of this Mac
	// inherit goes back to the default that inherited reports. Without it
	// there is none to go back to.
	inherit    func()
	inherited  func() destination
	inheriting func() bool
	manage     bool // offer the settings of the defaults

	rows []ui.Element
	keys []string
	at   string // the row with the focus, which outlives new information
}

type destinationOption struct {
	key, label, detail string
	selected, disabled bool
	pick               func()
}

func (p *destinationPicker) toggle() {
	if !p.open.Peek() {
		p.app.refreshSites()
	}
	p.open.Set(!p.open.Peek())
}

func (p *destinationPicker) popover(anchor ui.Element, at ui.Placement) {
	ui.PopoverBase(anchor, p.open, func(panel ui.Element) {
		p.at = ""
		panel.Label("Chat destination options").Style(stylePopover, s.Width(320), s.Radius(16)).OnKey(p.key)
		ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(440)).Children(func() {
			ui.Dynamic(func() {
				p.rows, p.keys = nil, nil
				p.options()
				p.focus(cmp.Or(p.at, p.first()))
			})
		})
	}, at)
}

func (p *destinationPicker) first() string {
	return "runtime:" + p.value().Host
}

func (p *destinationPicker) focus(key string) {
	if i := slices.Index(p.keys, key); i >= 0 {
		p.at = key
		p.rows[i].Focus()
	}
}

func (p *destinationPicker) key(k ui.KeyEvent) bool {
	if len(p.keys) == 0 || k.Mods != 0 {
		return false
	}
	n, i := len(p.keys), slices.Index(p.keys, p.at)
	switch k.Key {
	case ui.KeyDown:
		i = (i + 1) % n
	case ui.KeyUp:
		i = (max(i, 0) + n - 1) % n
	case ui.KeyHome:
		i = 0
	case ui.KeyEnd:
		i = n - 1
	default:
		return false
	}
	p.focus(p.keys[i])
	return true
}

func (p *destinationPicker) options() {
	now := p.value()
	if !p.localOnly {
		menuTitle("Chat lives on")
		for _, o := range p.runtimes(now) {
			p.row(o)
		}
		destinationDivider()
	}
	menuTitle("Tools run on")
	for _, o := range p.places(now) {
		p.row(o)
	}
	if problem := p.app.siteInfo(now.Host).problem; problem != "" {
		ui.Text(problem).Style(s.FontSize(12), s.LineHeight(1.35), s.TextColor(colMuted), s.Padding(4, 10, 6, 10))
	}
	if p.inherit == nil && !p.manage {
		return
	}
	destinationDivider()
	if p.inherit != nil {
		p.row(destinationOption{key: "inherit", label: "Use default", detail: p.app.destinationText(p.inherited()), selected: p.inheriting(), pick: func() {
			p.open.Set(false)
			p.inherit()
		}})
	}
	if p.manage {
		p.row(destinationOption{key: "manage", label: "Change defaults…", pick: func() {
			p.open.Set(false)
			p.app.openSettings("destinations")
		}})
	}
}

func destinationDivider() {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Margin(5, 0, 3, 0), s.Background(colEdge))
}

func (p *destinationPicker) runtimes(now destination) []destinationOption {
	a := p.app
	option := func(host, detail string) destinationOption {
		d := destination{Host: host, HostName: now.HostName}
		return destinationOption{key: "runtime:" + host, label: a.hostNamed(host, now.HostName), detail: detail, selected: now.Host == host, pick: func() {
			if p.value().Host != host {
				p.set(a.named(d))
			}
		}}
	}
	options := []destinationOption{option("", "")}
	for _, h := range a.hosts.Get() {
		detail := remoteBase(h.site.info.Get().workspace)
		switch h.state.Get() {
		case hostOffline:
			detail = "Offline"
		case hostLocked:
			detail = "No access"
		case hostConnecting:
			detail = "Connecting"
		case hostReady:
		}
		options = append(options, option(h.address, detail))
	}
	if _, paired := a.siteOf(now.Host); !paired {
		missing := option(now.Host, "No longer paired")
		missing.disabled = true
		options = append(options, missing)
	}
	return options
}

func (p *destinationPicker) places(now destination) []destinationOption {
	a := p.app
	_, paired := a.siteOf(now.Host)
	name := a.hostNamed(now.Host, now.HostName)
	option := func(machine, label, detail string) destinationOption {
		return destinationOption{key: "machine:" + machine, label: label, detail: detail, selected: now.Machine == machine, disabled: !paired, pick: func() {
			p.open.Set(false)
			p.set(a.named(destination{Host: now.Host, HostName: now.HostName, Machine: machine}))
		}}
	}
	options := []destinationOption{option("", "Automatic", "The runtime decides"), option(machineLocal, name+" only", "")}
	info := a.siteInfo(now.Host)
	listed := now.Machine == "" || now.Machine == machineLocal
	for _, m := range info.machines {
		if m.Connected && m.Workspace != "" {
			o := option(machineSelector(m), computerName(info.machines, m), m.Workspace)
			listed = listed || o.selected
			options = append(options, o)
		}
	}
	if !listed {
		problem := "Not confirmed"
		if a.machineProblem(now) != "" {
			problem = "Unavailable"
		}
		saved := option(now.Machine, a.machineNamed(now), problem)
		saved.disabled = true
		options = append(options, saved)
	}
	return append(options, idleComputers(info.machines, now, option)...)
}

// idleComputers are shown, but cannot be chosen.
func idleComputers(machines []runtime.SessionMachine, now destination, option func(machine, label, detail string) destinationOption) []destinationOption {
	chosen, _, _ := strings.Cut(now.Machine, "/")
	var options []destinationOption
	for _, m := range machines {
		if m.Connected && m.Workspace != "" || m.ID == chosen {
			continue
		}
		detail := "Not connected"
		if m.Connected {
			detail = "No workspace"
		}
		o := option(m.ID, computerName(machines, m), detail)
		o.disabled = true
		options = append(options, o)
	}
	return options
}

func (p *destinationPicker) row(o destinationOption) {
	el := ui.ButtonBase().Label(o.label).Role(ui.RoleRadio).Checked(o.selected).Disabled(o.disabled).FocusRing(false).
		Style(styleMenuItem, s.Justify(s.Start), s.Focused(s.Background(colControl), s.TextColor(colText)), s.When(o.disabled, s.TextColor(colFaint), s.Cursor(s.CursorDefault), s.Hover(s.Background(s.Transparent), s.TextColor(colFaint)))).
		OnClick(func() {
			p.at = o.key
			o.pick()
		}).Children(func() {
		ui.Text(o.label).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0))
		ui.Box().Style(s.Grow(1))
		if o.detail != "" {
			ui.Text(o.detail).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0), s.MaxWidth(140))
		}
		ui.Box().Style(square(14)).Children(func() {
			if o.selected {
				iconView(iconCheck, colText).Style(square(14))
			}
		})
	})
	if !o.disabled {
		p.rows, p.keys = append(p.rows, el), append(p.keys, o.key)
	}
}

// pill names the runtime of a chat and, after an arrow, the Computer
// its tools are limited to.
func (p *destinationPicker) pill(name string) ui.Element {
	a := p.app
	return ui.ButtonBase().Label(func() string { return name + ": " + a.destinationText(p.value()) }).
		Tooltip(func() string { return a.destinationHint(p.value()) }).Style(stylePill, s.MinWidth(0)).OnClick(p.toggle).Children(func() {
		ui.Show(func() bool { return p.value().Host != "" }, func() { iconView(iconServer, colText).Style(square(16)) }, func() { iconView(iconComputer, colText).Style(square(16)) })
		ui.Text(func() string {
			d := p.value()
			if d.onComputer() {
				d.Machine = ""
			}
			return a.destinationText(d)
		}).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(200))
		ui.Show(func() bool { return p.value().onComputer() }, func() {
			iconView(iconForward, colMuted).Style(square(9))
			ui.Text(func() string { return a.machineNamed(p.value()) }).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0), s.MaxWidth(230))
		})
		iconView(iconForward, colMuted).Style(square(9), s.Rotate(90))
	})
}

// chatDestination is the picker above the message of a new chat.
func (a *app) chatDestination(c *chat) {
	p := &destinationPicker{
		app: a, open: a.destinationMenu, localOnly: c.place != nil, manage: true,
		value:      func() destination { return a.destinationOf(c) },
		set:        func(d destination) { c.problem.Set(""); c.override.Set(&d) },
		inherit:    func() { c.problem.Set(""); c.override.Set(nil) },
		inherited:  func() destination { return a.inheritedDestination(c) },
		inheriting: func() bool { return c.override.Get() == nil },
	}
	p.popover(p.pill("Chat destination"), ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: 6})
}

// servedFolder stands in place of the project of a chat on a paired host.
func (a *app) servedFolder(c *chat) {
	folder := func() string { return a.siteInfo(a.destinationOf(c).Host).workspace }
	ui.Row().Label("Folder on the paired host").Tooltip(func() string {
		if folder() == "" {
			return ""
		}
		d := a.destinationOf(c)
		return a.hostNamed(d.Host, d.HostName) + " works in its own " + folder() + ". Nothing is copied from this Mac."
	}).Style(s.Align(s.Center), s.Gap(5), s.Height(28), s.Padding(0, 8), s.MinWidth(0), s.TextColor(colMuted)).Children(func() {
		iconView(iconFolder, colMuted).Style(square(16))
		ui.Text(func() string {
			if folder() == "" {
				return "Folder not known yet"
			}
			d := a.destinationOf(c)
			return remoteBase(folder()) + " on " + a.hostNamed(d.Host, d.HostName)
		}).Style(s.FontSize(13), s.SingleLine(true), s.MinWidth(0))
	})
}

func (a *app) destinationWarning(c *chat) {
	text := func() string {
		if problem := a.destinationProblem(c); problem != c.problem.Get() {
			return problem
		}
		return ""
	}
	ui.Show(func() bool { return text() != "" }, func() {
		ui.Text(text).Selectable().Style(s.FontSize(13), s.TextColor(colOrange), s.Padding(0, composerInset, 10, composerInset))
	})
}

// chatPlace says beside the title of a saved chat where it works, unless that
// is simply this Mac.
func (a *app) chatPlace() {
	place := func() string {
		c := a.current.Get()
		if !c.ordinary() || c.id.Get() == "" {
			return ""
		}
		if d := a.destinationOf(c); d.Host != "" || d.Machine != "" {
			return a.destinationText(d)
		}
		return ""
	}
	ui.Show(func() bool { return place() != "" }, func() {
		ui.Text(place).Tooltip(func() string { return a.destinationHint(a.destinationOf(a.current.Get())) }).
			Style(s.FontSize(13), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0))
	})
}

func (a *app) destinationsPage() {
	settingGroup("Default", func() {
		settingRow("All new chats", "Where new chats live and where their tools run. A chat keeps its place once it started. Assistants follow their own settings.", func() { a.defaultPicker("") })
	})
	settingGroup("Projects", func() {
		ui.For(a.projects, func(dir string) string { return dir }, func(dir string) {
			settingRow(filepath.Base(dir), dir, func() { a.defaultPicker(dir) })
		})
		ui.Show(func() bool { return len(a.projects.Get()) == 0 }, func() {
			settingRow("No projects", "Add a project to give it a default of its own", nil)
		})
	})
	ui.Text("A paired host works in its own folder and a Computer in the workspace it offers. Callosum copies nothing between them, and a workspace is not a sandbox.").
		Style(s.FontSize(13), s.LineHeight(1.4), s.TextColor(colMuted), s.Padding(20, 0, 0, 0), s.MaxWidth(570))
}

func (a *app) defaultPicker(project string) {
	p := &destinationPicker{
		app: a, open: ui.NewSignal(false),
		value: func() destination { return a.defaultDestination(project) },
		set:   func(d destination) { a.setDefaultDestination(project, &d) },
	}
	name := "Default destination"
	if project != "" {
		name = "Destination of " + filepath.Base(project)
		p.inherit = func() { a.setDefaultDestination(project, nil) }
		p.inherited = func() destination { return a.defaultDestination("") }
		p.inheriting = func() bool { _, own := a.destinations.Get()[project]; return !own }
	}
	ui.Column().Style(s.Align(s.End), s.Gap(4), s.NoShrink(true)).Children(func() {
		anchor := p.pill(name).Style(s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline))
		p.popover(anchor, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
		note := func() string {
			if p.inherit != nil && p.inheriting() {
				return "Follows the default"
			}
			d := p.value()
			if _, paired := a.siteOf(d.Host); !paired {
				return "No longer paired"
			}
			if problem := a.machineProblem(d); problem != "" {
				return "This Computer " + problem
			}
			return ""
		}
		ui.Show(func() bool { return note() != "" }, func() {
			ui.Text(note).Style(s.FontSize(12), s.TextColor(colMuted), s.Padding(0, 4))
		})
	})
}
