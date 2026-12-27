package main

import (
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const listenerNote = "Webhooks need a listener, which is off by default. Start it in the project folder with callosum assistant listen-events."

func (a *app) automationsView(p *automationsPage) {
	ui.ScrollView().Label(automationsName).Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, 24, 32, 24)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center), s.Padding(0, overviewInset)).Children(func() {
					ui.Text(automationsName).Style(s.FontSize(28), s.LetterSpacing(-0.2))
					ui.Show(func() bool { return p.loading.Get() && !p.known.Get() }, func() { ui.Spinner().Label("Loading " + automationsName).Style(square(13)) })
				})
				ui.Text("When an event matches a rule, the assistant investigates without a message from you.").
					Style(s.FontSize(13), s.TextColor(colMuted), s.Padding(4, overviewInset, 0, overviewInset))
				ui.Show(func() bool { return p.problem.Get() != "" }, func() {
					ui.Text(p.problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.Padding(10, overviewInset, 0, overviewInset))
				})
				a.rulesView(p)
				a.eventsView(p)
			})
		})
	})
	a.ruleDialog(p)
}

func automationsEmpty(p *automationsPage, none func() bool, text string) {
	ui.Show(func() bool { return p.known.Get() && none() }, func() {
		ui.Text(text).Style(s.FontSize(14), s.LineHeight(1.4), s.TextColor(colFaint), s.Padding(4, overviewInset))
	})
}

func (a *app) rulesView(p *automationsPage) {
	overviewHeading(func() string { return "Rules" }, func() bool { return false }, func() {
		overviewButton("New rule", "New rule", func() { p.adding.Set(true) }).Disabled(func() bool { return !p.known.Get() })
	})
	ui.For(p.rules, func(r automationRule) automationRule { return r }, a.ruleRow)
	automationsEmpty(p, func() bool { return len(p.rules.Get()) == 0 }, "No rules yet")
}

func (a *app) ruleRow(r automationRule) {
	ui.Row().Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, overviewInset), s.Gap(10), s.Align(s.Center)).Children(func() {
		iconView(iconBolt, colMuted).Style(square(16), s.AlignSelf(s.Start), s.Margin(1, 0, 0, 0))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(r.title).TooltipTruncated().Style(s.FontSize(14), s.TextColor(colText), s.SingleLine(true))
			ui.Text(r.objective).TooltipTruncated().Style(s.FontSize(13), s.TextColor(colSecondary), s.SingleLine(true))
			ui.Text(r.detail).TooltipTruncated().Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true))
			if r.ended {
				ui.Text("Starts nothing: the responsibility ended").Style(s.FontSize(12), s.TextColor(colRed))
			}
		})
		label := "Actions for " + r.title
		ui.ButtonBase().Label(label).Tooltip(label).Style(styleIconButton).Children(func() {
			iconView(iconMore, colMuted).Style(square(15))
		}).PopoverMenuButton(func(m *ui.Menu) {
			m.Item("Remove rule").OnClick(func() { a.removeRule(r) })
		}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 4}, Panel: stylePopover, Item: s.Of(s.Radius(9), s.FontSize(13))})
	})
}

func (a *app) eventsView(p *automationsPage) {
	folded := func() int {
		if p.whole.Get() {
			return 0
		}
		return max(len(p.events.Get())-recordFold, 0)
	}
	shown := ui.NewMemoFunc(func() []automationEvent { return p.events.Get()[:len(p.events.Get())-folded()] }, slices.Equal)
	overviewHeading(func() string { return "Recent events" }, func() bool { return false }, func() {})
	ui.For(shown, func(e automationEvent) automationEvent { return e }, func(e automationEvent) { a.eventRow(p, e) })
	ui.Show(func() bool { return folded() > 0 }, func() {
		more := func() string { return fmt.Sprintf("Show %d more", folded()) }
		ui.Row().Label(more).Role(ui.RoleButton).Style(styleRow, s.Padding(0, overviewInset, 0, recordIndent)).OnClick(func() { p.whole.Set(true) }).Children(func() {
			ui.Text(more).Style(styleRowText, s.FontSize(13), s.TextColor(colMuted))
		})
	})
	automationsEmpty(p, func() bool { return len(p.events.Get()) == 0 }, "No events yet. "+listenerNote)
}

func (a *app) eventRow(p *automationsPage, e automationEvent) {
	chosen := func() bool { return p.chosen.Get() == e.id }
	ui.Column().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
		ui.Row().Label(e.title+", "+e.status).Role(ui.RoleButton).Expanded(chosen).Style(styleOverviewRow, s.When(chosen, styleRowSelected)).OnClick(func() {
			if chosen() {
				p.chosen.Set(0)
				return
			}
			p.chosen.Set(e.id)
		}).Children(func() {
			ui.Show(func() bool { return e.look == lookRunning || p.opening.Get() == e.id }, func() { ui.Spinner().Label(workingStatus).Style(square(14), s.Margin(0, 1)) }, func() {
				glyph, color := e.look.icon()
				iconView(glyph, color).Style(square(16))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(e.title).TooltipTruncated().Style(s.FontSize(14), s.TextColor(colText), s.SingleLine(true))
				ui.Row().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text(e.status).TooltipTruncated().Style(s.FontSize(12), s.TextColor(e.look.statusColor()), s.SingleLine(true), s.MinWidth(0))
					ui.Text("· "+joinDetail(e.source, e.place)).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true), s.NoShrink(true))
				})
			})
			ui.Text(e.when).Style(s.FontSize(12), s.TextColor(colMuted), s.NoShrink(true))
			if e.hasConversation {
				overviewButton("Open", "Open investigation of "+e.title, func() { a.openInvestigation(p, e) })
			}
		})
		ui.Show(func() bool { return p.missed.Get().id == e.id }, func() {
			ui.Text(func() string { return p.missed.Get().reason }).Style(s.FontSize(12), s.TextColor(colRed), s.Padding(4, overviewInset, 4, recordIndent))
		})
		ui.Show(chosen, func() { a.eventDetails(e) })
	})
}

func (a *app) eventDetails(e automationEvent) {
	ui.Column().Label("Details of "+e.title).Style(s.Width(s.Fill), s.Padding(8, overviewInset, 12, recordIndent), s.Gap(4)).Children(func() {
		detailLine("Summary", e.summary)
		detailLine("Rule", e.rule)
		a.buildPage(e)
	})
}

func (a *app) buildPage(e automationEvent) {
	if e.link != "" && a.system.openURL != nil {
		overviewButton("Open build page", "Open build page", func() { a.system.openURL(e.link) }).Tooltip(e.link).Style(s.AlignSelf(s.Start))
	}
}

// promptView shows what began a turn. A run started by an event was not asked
// for by the user, so its event stands in place of a message.
func (a *app) promptView(c *chat, t *turn) {
	if t.prompt == "" {
		return
	}
	ui.DynamicOn(c.event.Get, func(e automationEvent) {
		if e.id == 0 || e.investigation.run != t.runID {
			bubble(t.prompt)
			return
		}
		a.eventPrompt(t, e)
	})
}

func (a *app) eventPrompt(t *turn, e automationEvent) {
	whole := ui.NewSignal(false)
	ui.Column().Label("Event that started this chat").Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			iconView(iconBolt, colMuted).Style(square(16))
			ui.Text(e.title).Style(s.FontSize(14), s.FontWeight(s.Semibold), s.SingleLine(true), s.MinWidth(0))
			ui.Text(joinDetail("Started automatically", e.source, e.when)).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true), s.NoShrink(true))
		})
		if e.summary != "" {
			ui.Text(e.summary).Selectable().Style(s.FontSize(14), s.LineHeight(1.45), s.TextColor(colSecondary))
		}
		ui.Row().Style(s.Gap(8)).Children(func() {
			overviewButton("Show in Automations", "Show event in Automations", func() { a.showEvent(e) })
			a.buildPage(e)
			overviewButton("Prompt", "Show the prompt", func() { whole.Set(!whole.Peek()) }).Expanded(whole)
		})
		ui.Show(whole, func() { bubble(t.prompt) })
	})
}

func (a *app) ruleDialog(p *automationsPage) {
	ui.DialogBase(p.adding, func(backdrop, panel ui.Element) {
		f := newRuleForm(p.targets.Peek())
		backdrop.Style(s.Justify(s.Center), s.Padding(20), s.Background(s.RGBA(0, 0, 0, 0.135)))
		panel.Label("New rule").Style(stylePopover, s.Width(s.Fill), s.MaxWidth(520), s.Padding(20), s.Gap(16), s.TextColor(colText)).Children(func() {
			ui.Text("When a build fails").Style(s.FontSize(16), s.FontWeight(s.Semibold))
			if f.target.Peek() == "" {
				a.noTargets(p)
				return
			}
			a.ruleFields(p, f)
			ui.Show(func() bool { return f.problem.Get() != "" }, func() {
				ui.Text(f.problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed))
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(8)).Children(func() {
				overviewButton("Cancel", "Cancel", func() { p.adding.Set(false) })
				overviewButton("Add rule", "Add rule", func() { a.addRule(p, f) }).Disabled(f.saving).
					Style(s.Background(colBlue), s.TextColor(s.Hex("#FFFFFF")), s.Hover(s.Background(colBlue), s.Opacity(0.9)), s.Pressed(s.Background(colBlue), s.Opacity(0.8)))
			})
		})
	})
}

func (a *app) noTargets(p *automationsPage) {
	ui.Text("No active responsibilities").Style(s.FontSize(14))
	cleanupNote("A rule starts work on a responsibility that an assistant already has. Give it one from the project folder: callosum assistant assign NAME OBJECTIVE")
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
		overviewButton("Close", "Close", func() { p.adding.Set(false) })
	})
}

func (a *app) ruleFields(p *automationsPage, f *ruleForm) {
	field := func(name string, control func()) {
		ui.Row().Style(s.Width(s.Fill), s.Gap(16), s.Align(s.Start)).Children(func() {
			ui.Text(name).Style(s.Width(72), s.NoShrink(true), s.FontSize(13), s.TextColor(colMuted), s.Padding(6, 0, 0, 0))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(control)
		})
	}
	add := func() { a.addRule(p, f) }
	field("From", func() {
		source := func(on *ui.Signal[bool], label, about string) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.MinHeight(28)).Children(func() {
				ui.Checkbox(on, label).Style(s.FontSize(13))
				ui.Text(about).Style(s.FontSize(12), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0))
			})
		}
		source(f.ci, "CI webhook", "Signed requests to /events/ci")
		source(f.jobs, "Build jobs", "Jobs you follow with callosum assistant watch-build")
		settingField(f.others, "Other webhooks", "Other webhook names, separated by commas", add).Style(s.Width(s.Fill))
		cleanupNote(listenerNote)
	})
	field("Only on", func() {
		settingField(f.subject, "Branch or job", "Any branch or job", add).Style(s.Width(s.Fill))
	})
	field("Start", func() {
		targets := p.targets.Peek()
		ids := make([]string, len(targets))
		for i, t := range targets {
			ids[i] = t.id
		}
		ui.SelectNamed(f.target, ids, func(id string) string {
			i := slices.IndexFunc(targets, func(t ruleTarget) bool { return t.id == id })
			if i < 0 {
				return ""
			}
			return targets[i].name
		}).Label("Responsibility").Style(s.Width(s.Fill), s.Height(30), s.Padding(0, 11), s.Radius(9), s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline), s.FontSize(13))
	})
}
