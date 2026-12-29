package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	callosum "github.com/cheetahbyte/project-callosum"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const settingsWidth = 768

type settingsPage struct {
	id, group, title, about string
	words                   string // what else the search finds it by
	icon                    *icon
	view                    func(a *app)
}

func settingsPages() []settingsPage {
	return []settingsPage{
		{"account", "Account", "Account", "Connect this Mac to the Soma account its agents use", "soma sign in login server model disconnect", iconAccount, (*app).accountPage},
		{"usage", "Account", "Usage", "See how much of your providers' limits is used", "limits provider subscription", iconUsage, (*app).usagePage},
		{"general", "App", "General", "Choose how Callosum behaves on this Mac", "notifications sleep awake login permissions full access data folder menu bar update version", iconSettings, (*app).generalPage},
		{"assistants", "App", "Assistants", "", "new create remove archive instructions memory avatar projects model effort integrations profile", iconChat, (*app).assistantsPage},
		{"appearance", "App", "Appearance", "Choose how Callosum looks", "dark light color mode theme glass sidebar avatar animation", iconAppearance, (*app).appearancePage},
		{"shortcuts", "App", "Keyboard shortcuts", "Work without the mouse", "keys", iconKeyboard, (*app).shortcutsPage},
		{"destinations", "App", "New chats", "Choose where new chats live and where their tools run", "destination runtime computer machine default project workspace mac mini", iconComputer, (*app).destinationsPage},
		{"integrations", "Connections", "MCP servers", "Manage integrations on a runtime and assign them in Assistants", "tools server mcp integrations", iconBolt, (*app).integrationsPage},
		{"hosts", "Connections", "Hosts", "Check local runtimes and connect to other computers", "remote runtime pair invitation computer version update", iconServer, (*app).hostsPage},
	}
}

func (a *app) openSettings(page string) {
	a.leaveRecords()
	a.settingsQuery.Set("")
	a.settings.Set(page)
	a.enterPage(page)
}

func (a *app) enterPage(page string) {
	switch page {
	case "account":
		a.refreshSoma()
	case "usage":
		a.refreshUsage()
	case "destinations", "hosts":
		a.refreshSites()
	case "general":
		a.refreshNotificationStatus()
		if a.system.openAtLogin != nil {
			a.atLogin.Set(a.system.openAtLogin())
		}
	}
}

func (a *app) settingsView() {
	ui.OnCleanup(func() { a.editingAssistant.Set(nil) })
	pages := settingsPages()
	bar := ui.Current().TitleBar()
	ui.Shortcut(0, ui.KeyEscape, func() { a.settings.Set("") })
	ui.Column().Style(styleSidebar).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.NoShrink(true), s.Dynamic(func() s.Attr { return s.Height(max(bar.Get().Height, topBarHeight)) }))
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 8), s.Gap(12), s.NoShrink(true)).Children(func() {
			ui.Row().Label("Back to app").Role(ui.RoleButton).Style(styleRow, s.TextColor(colText)).OnClick(func() { a.settings.Set("") }).Children(func() {
				iconView(iconArrowLeft, colText).Style(square(16))
				ui.Text("Back to app").Style(styleRowText)
			})
			ui.Row().Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 13), s.Gap(9), s.Align(s.Center), s.Radius(16), s.BorderWidth(1), s.BorderColor(colOutline)).Children(func() {
				iconView(iconSearch, colText).Style(square(15), s.TextColor(colMuted))
				ui.TextInput(a.settingsQuery).Placeholder("Search").Label("Search settings").Style(styleField, s.Grow(1), s.MinWidth(0), s.Padding(0), s.Background(s.Transparent), s.BorderWidth(0), s.FontSize(13.5), s.Focused(s.BorderWidth(0)))
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 8, 16, 8), s.Gap(1)).Children(func() {
				ui.Dynamic(func() {
					q, group, found := strings.ToLower(strings.TrimSpace(a.settingsQuery.Get())), "", false
					for _, page := range pages {
						if !strings.Contains(strings.ToLower(page.title+" "+page.words), q) {
							continue
						}
						if page.group != group {
							group = page.group
							section(group)
						}
						found = true
						ui.Row().Label(page.title).Role(ui.RoleButton).Style(styleRow, s.When(func() bool { return a.settings.Get() == page.id }, styleRowSelected)).
							OnClick(func() {
								a.settings.Set(page.id)
								a.enterPage(page.id)
							}).Children(func() {
							iconView(page.icon, colText).Style(square(16))
							ui.Text(page.title).Style(styleRowText)
						})
					}
					if !found {
						ui.Text("No settings found").Style(s.FontSize(13.5), s.TextColor(colFaint), s.Padding(16, 8))
					}
				})
			})
		})
	})
	ui.Column().Style(canvasSurface(func() bool { return true })).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true))
		ui.Dynamic(func() {
			i := slices.IndexFunc(pages, func(p settingsPage) bool { return p.id == a.settings.Get() })
			if i < 0 {
				return
			}
			page := pages[i]
			ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(64, 32, 48, 32)).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.MaxWidth(settingsWidth)).Children(func() {
						a.settingContent(page)
					})
				})
			})
			a.settingsFooter(page.id)
		})
	})
}

func (a *app) settingContent(page settingsPage) {
	if page.id == "assistants" {
		if p := a.editingAssistant.Get(); p != nil {
			p.view(a)
			return
		}
		page.view(a)
		return
	}
	ui.Text(page.title).Style(s.FontSize(24), s.LetterSpacing(-0.2))
	ui.Text(page.about).Style(s.FontSize(14), s.TextColor(colMuted), s.Padding(8, 0, 0, 0))
	page.view(a)
}

// settingGroup is a titled list of rows between hairlines.
func settingGroup(title string, rows func()) {
	ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Medium), s.Padding(44, 0, 16, 0))
	ui.Column().Style(s.Width(s.Fill)).Children(rows)
}

func settingRow[V ui.StringValue](title string, about V, control func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(24), s.Padding(15, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(5)).Children(func() {
			ui.Text(title).Style(s.FontSize(13.5), s.FontWeight(s.Medium))
			ui.Text(about).Selectable().Style(s.FontSize(13), s.LineHeight(1.4), s.TextColor(colMuted), s.MaxWidth(570))
		})
		if control != nil {
			control()
		}
	})
}

func settingButton(label string, click func()) ui.Element {
	return ui.Row().Label(label).Role(ui.RoleButton).Style(s.Height(28), s.Padding(0, 11), s.NoShrink(true), s.Align(s.Center), s.Radius(9), s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected))).OnClick(click).Children(func() {
		ui.Text(label).Style(s.FontSize(13), s.FontWeight(s.Medium))
	})
}

// confirmButton asks once more in place before it acts.
func confirmButton(label, sure string, act func()) {
	asked := ui.NewSignal(false)
	ui.Show(asked, func() {
		ui.Row().Style(s.Gap(8), s.NoShrink(true)).Children(func() {
			settingButton("Cancel", func() { asked.Set(false) })
			settingButton(sure, act).Style(s.TextColor(colRed))
		})
	}, func() { settingButton(label, func() { asked.Set(true) }) })
}

func settingField(value *ui.Signal[string], label, placeholder string, submit func()) ui.Element {
	return ui.TextInput(value).Placeholder(placeholder).OnSubmit(submit).Label(label).Style(styleField, s.Width(250), s.Height(30), s.Padding(0, 11), s.Radius(9), s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline), s.FontSize(13))
}

func settingValue[V ui.StringValue](text V) {
	ui.Text(text).Selectable().Style(s.FontSize(13), s.TextColor(colSecondary), s.SingleLine(true), s.MaxWidth(300))
}

func (a *app) generalPage() {
	settingGroup("Permissions", func() {
		settingRow("Full access", "Agents can edit files and run commands as you, on this Mac and with the network, without asking. Callosum has no restricted mode.", func() { settingValue("Always on") })
	})
	a.notificationRows()
	settingGroup("General", func() {
		settingRow("Prevent sleep while running", "Keep this Mac awake while Callosum follows work", func() { a.toggle("Prevent sleep while running", a.prefs.awake, a.savePreferences) })
		if a.system.setLoginItem != nil {
			settingRow("Open at login", "Start Callosum when you log in to this Mac", func() {
				a.toggle("Open at login", a.atLogin, func() {
					if err := a.system.setLoginItem(a.atLogin.Peek()); err != nil {
						a.settingsProblem.Set("Could not change the login item: " + err.Error())
						a.atLogin.Set(a.system.openAtLogin())
					}
				})
			})
		}
		settingRow("Data folder", a.back.dataDir, func() {
			if a.system.reveal != nil {
				settingButton("Show in Finder", func() { a.system.reveal(a.back.dataDir) })
			}
		})
	})
	if a.system.tray != nil {
		a.menuBarSettings()
	}
	a.updateSettings()
	a.settingsNote()
}

func (a *app) updateSettings() {
	settingGroup("Updates", func() {
		found := a.system.updates
		if found == nil {
			settingRow("Version", "This copy was built on this Mac and does not update itself", func() { settingValue("Local build") })
			return
		}
		settingRow("Version "+a.system.version, "New versions show what changed before you install them", func() { settingButton("Check for updates", found.check) })
		automatic := ui.NewSignal(found.automatic())
		settingRow("Check automatically", "Look for a new version once a day", func() {
			a.toggle("Check automatically", automatic, func() { found.setAutomatic(automatic.Peek()) })
		})
	})
}

func (a *app) settingsNote() {
	ui.Show(func() bool { return a.settingsProblem.Get() != "" }, func() {
		ui.Text(a.settingsProblem).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.Padding(16, 0))
	})
}

func (a *app) appearancePage() {
	settingGroup("Visual style", func() {
		settingRow("Color mode", "Use light or dark colors, or follow your system setting", func() {
			ui.Row().Style(s.Gap(14), s.NoShrink(true)).Children(func() {
				a.modeCard("System", modeSystem)
				a.modeCard("Light", modeLight)
				a.modeCard("Dark", modeDark)
			})
		})
		settingRow("Glass sidebar", "Let what is behind the window show through the sidebar", func() { a.toggle("Glass sidebar", a.prefs.glass, a.savePreferences) })
		settingRow("Animated assistants", "Move the faces of assistants. They also rest when your Mac reduces motion", func() { a.toggle("Animated assistants", a.prefs.motion, a.savePreferences) })
	})
}

func (a *app) modeCard(label, mode string) {
	chosen := func() bool { return a.prefs.mode.Get() == mode }
	ui.Column().Label(label).Tooltip(label).Role(ui.RoleRadio).Checked(chosen).Style(s.Padding(2), s.Radius(12), s.BorderWidth(2), s.BorderColor(s.Transparent), s.Cursor(s.CursorPointer), s.When(chosen, s.BorderColor(colBlue))).
		OnClick(func() { a.setMode(mode) }).Children(func() {
		ui.Row().Style(s.Width(76), s.Height(54), s.Radius(9), s.Overflow(s.Clip), s.BorderWidth(1), s.BorderColor(colOutline)).Children(func() {
			switch mode {
			case modeLight:
				miniature(false, 76)
			case modeDark:
				miniature(true, 76)
			default:
				miniature(false, 38)
				miniature(true, 38)
			}
		})
	})
}

// miniature draws the app in one mode, whatever the mode it shows in.
func miniature(dark bool, width float32) {
	canvas, side, line, accent := s.Hex("#FFFFFF"), s.Hex("#EDEDEE"), s.Hex("#C9CACC"), s.Hex("#5BA8F7")
	if dark {
		canvas, side, line = s.Hex("#111213"), s.Hex("#2A2B2C"), s.Hex("#55575A")
	}
	ui.Row().Style(s.Width(width), s.Height(s.Fill), s.NoShrink(true), s.Background(canvas)).Children(func() {
		ui.Box().Style(s.Width(width/4), s.Height(s.Fill), s.Background(side))
		ui.Column().Style(s.Grow(1), s.Padding(9, 6), s.Gap(5)).Children(func() {
			for i, part := range []float32{0.9, 0.6, 0.75, 0.95} {
				color := line
				if i == 0 || i == 3 {
					color = accent
				}
				ui.Box().Style(s.Width((width*3/4-12)*part), s.Height(3), s.Radius(1.5), s.Background(color))
			}
		})
	})
}

func (a *app) shortcutsPage() {
	for _, group := range []struct {
		title string
		keys  [][2]string
	}{
		{"App", [][2]string{{"New chat", "⌘N"}, {"Command palette", "⌘K"}, {"Open folder", "⌘O"}, {"Settings", "⌘,"}, {"Show or hide the sidebar", "⌘B"}, {"Show or hide Code Review", "⇧⌘R"}, {"Open terminal", "⌘J"}, {"Refresh chats", "⌘R"}}},
		{"Messages", [][2]string{{"Send", "Return"}, {"New line", "⇧Return"}, {"Choose a skill", "/"}, {"Attach files", "⌘U"}}},
		{"Questions", [][2]string{{"Choose an option", "1 to 6"}, {"Send the chosen option", "Return"}}},
	} {
		settingGroup(group.title, func() {
			for _, key := range group.keys {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(11, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colBorder)).Children(func() {
					ui.Text(key[0]).Style(s.FontSize(13.5), s.Grow(1))
					ui.Text(key[1]).Style(s.FontSize(13), s.TextColor(colMuted))
				})
			}
		})
	}
}

func (a *app) refreshUsage() {
	a.usageLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
		defer cancel()
		usage := a.back.runtime(a.back.home).ProviderUsage(ctx)
		a.ui.Post(func() {
			a.usageLoading.Set(false)
			a.usage.Set(usage)
		})
	}()
}

func (a *app) usagePage() {
	settingGroup("Limits", func() {
		ui.Dynamic(func() {
			usage := a.usage.Get()
			for _, w := range usage.Windows {
				about := fmt.Sprintf("%.0f%% used", w.UsedPercent)
				if w.ResetsAt > 0 {
					about += ", resets " + resetLabel(time.Unix(w.ResetsAt, 0), time.Now())
				}
				settingRow(strings.TrimSpace(w.API+" "+w.Name), about, func() {
					used := float32(min(max(w.UsedPercent, 0), 100)) / 100
					color := colBlue
					if used >= 0.9 {
						color = colRed
					}
					ui.Box().Style(s.Width(160), s.Height(6), s.NoShrink(true), s.Radius(3), s.Background(colOutline)).Children(func() {
						ui.Box().Style(s.Width(160*used), s.Height(6), s.Radius(3), s.Background(color))
					})
				})
			}
			switch {
			case usage.Error != "":
				settingRow("Usage is not available", strings.ToUpper(usage.Error[:1])+usage.Error[1:], nil)
			case a.usageLoading.Get() && len(usage.Windows) == 0:
				settingRow("Reading usage", "Asking Soma for the latest limits", func() { ui.Spinner().Style(square(16)) })
			case len(usage.Windows) == 0:
				settingRow("No limits reported", "Soma has no recent limits of your providers", nil)
			}
		})
	})
}

func resetLabel(at, now time.Time) string {
	switch left := at.Sub(now).Round(time.Minute); {
	case left <= 0:
		return "now"
	case left < time.Hour:
		return fmt.Sprintf("in %dm", int(left.Minutes()))
	case left < 24*time.Hour:
		return fmt.Sprintf("in %dh %dm", int(left.Hours()), int(left.Minutes())%60)
	default:
		return at.Local().Format("Monday 15:04")
	}
}

func (a *app) refreshSoma() {
	connector := a.connector()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
		defer cancel()
		status := connector.Status(ctx)
		a.ui.Post(func() { a.takeSoma(status) })
	}()
}

func (a *app) takeSoma(status runtime.SomaStatus) {
	if a.somaServer.Peek() == "" {
		a.somaServer.Set(cmp.Or(status.Endpoint, a.cfg.previousSomaServer()))
	}
	previous := a.soma.Peek()
	if a.catalogSource.host == "" && (previous.User != status.User || previous.Endpoint != status.Endpoint || previous.Source != status.Source) {
		a.catalogSource = link{}
		a.catalogRequest++
		a.loadingModels.Set(false)
		a.catalog.Set(runtime.ModelCatalog{})
	}
	a.soma.Set(status)
}

func (a *app) signIn() {
	server := strings.TrimSpace(a.somaServer.Peek())
	if server == "" {
		a.settingsProblem.Set("Enter the address of your Soma server first.")
		return
	}
	a.settingsProblem.Set("")
	ready, err := a.connector().SignIn(server, "")
	if err != nil {
		a.settingsProblem.Set(err.Error())
		return
	}
	connector := a.connector()
	go func() {
		select {
		case <-ready:
		case <-a.ctx.Done():
			return
		}
		status := connector.Status(a.ctx)
		a.ui.Post(func() {
			a.takeSoma(status)
			if in := status.SignIn; in != nil && in.State == runtime.SignInPending && a.system.openURL != nil {
				a.system.openURL(cmp.Or(in.VerificationURLComplete, in.VerificationURL))
			}
		})
		connector.Await(a.ctx)
		if a.ctx.Err() == nil {
			a.ui.Post(a.refreshSoma)
		}
	}()
}

func (a *app) signOut() {
	connector := a.connector()
	go func() {
		revoke, err := connector.Disconnect()
		message := ""
		if err != nil {
			message = err.Error()
		} else {
			ctx, cancel := context.WithTimeout(a.ctx, callTimeout)
			message = revoke(ctx)
			cancel()
		}
		a.ui.Post(func() {
			a.settingsProblem.Set(message)
			a.refreshSoma()
		})
	}()
}

func (a *app) accountPage() {
	settingGroup("Soma", func() {
		ui.Dynamic(func() {
			status := a.soma.Get()
			in := status.SignIn
			switch {
			case status.Version == 0:
				settingRow("Checking the connection", "Asking Soma whether this Mac is still accepted", func() { ui.Spinner().Style(square(16)) })
			case in != nil && (in.State == runtime.SignInStarting || in.State == runtime.SignInPending):
				a.signInRows(in)
			default:
				a.somaRows(status)
			}
		})
	})
	a.settingsNote()
}

func (a *app) somaRows(status runtime.SomaStatus) {
	connected := status.State == runtime.SomaReady || status.State == runtime.SomaUnavailable
	title, about := somaSummary(status)
	settingRow(title, about, func() {
		if connected && status.Source == runtime.SomaSourceConnection {
			confirmButton("Disconnect", "Disconnect this Mac", a.signOut)
		}
	})
	if in := status.SignIn; in != nil && in.Message != "" {
		settingRow("The last sign-in did not finish", in.Message, nil)
	}
	label := "Connect"
	if connected {
		label = "Connect again"
		settingRow("Default model", "Used by new work without a model of its own", func() {
			settingValue(strings.TrimSpace(cmp.Or(status.Model, "Not set") + " " + status.Effort))
		})
	}
	if status.Source == runtime.SomaSourceManual {
		return // the environment or a settings file decides
	}
	settingRow("Server", "The address of your Soma server", func() {
		settingField(a.somaServer, "Soma server", "https://soma.example", a.signIn)
		settingButton(label, a.signIn)
	})
}

func (a *app) signInRows(in *runtime.SomaSignIn) {
	if in.State == runtime.SignInStarting {
		settingRow("Connecting", "Asking "+in.Endpoint+" for a code", func() { ui.Spinner().Style(square(16)) })
		return
	}
	settingRow("Approve this Mac", "Sign in on the page that opened, check that it shows this code, then approve. This page updates by itself.", func() {
		ui.Text(in.UserCode).Selectable().Style(s.FontSize(18), s.FontWeight(s.Semibold), s.Font("Menlo"))
	})
	settingRow("Waiting for approval", in.Endpoint, func() {
		if a.system.openURL != nil {
			settingButton("Open page", func() { a.system.openURL(cmp.Or(in.VerificationURLComplete, in.VerificationURL)) })
		}
		settingButton("Cancel", func() {
			connector := a.connector()
			go func() {
				connector.Cancel(in.ID)
				a.ui.Post(a.refreshSoma)
			}()
		})
	})
}

func somaSummary(status runtime.SomaStatus) (title, about string) {
	who := cmp.Or(status.User, "your account")
	switch status.State {
	case runtime.SomaReady:
		return "Connected as " + who, status.Endpoint
	case runtime.SomaRejected:
		return "Soma no longer accepts this Mac", cmp.Or(status.Message, "Connect again to run agents here.")
	case runtime.SomaUnavailable:
		return "Soma could not be reached", cmp.Or(status.Message, status.Endpoint)
	case runtime.SomaMissing:
		return "Not connected", "Agents on this Mac need a Soma account. Paired hosts have their own."
	default:
		return "Connection not checked", cmp.Or(status.Message, status.Endpoint)
	}
}

func (a *app) hostsPage() {
	a.localRuntimeSettings()
	settingGroup("Paired hosts", func() {
		ui.For(a.hosts, func(h *pairedHost) string { return h.address }, a.hostSettings)
		ui.Show(func() bool { return len(a.hosts.Get()) == 0 }, func() {
			settingRow("No paired hosts", "Pair one below to use its assistants and chats from this Mac", nil)
		})
	})
	invitation, name := ui.NewSignal(""), ui.NewSignal("")
	busy, problem := ui.NewSignal(false), ui.NewSignal("")
	pair := func() {
		if busy.Peek() || strings.TrimSpace(invitation.Peek()) == "" {
			return
		}
		busy.Set(true)
		problem.Set("")
		a.pair(invitation.Peek(), name.Peek(), func(err error) {
			busy.Set(false)
			if err != nil {
				problem.Set(err.Error())
				return
			}
			invitation.Set("")
			name.Set("")
		})
	}
	settingGroup("Pair a host", func() {
		settingRow("Name", "What to call it on this Mac", func() { settingField(name, "Host name", "MiniPC", pair) })
		settingRow("Invitation", "Run callosum device invite with a name for this Mac on the host, and paste the result. It works once, for ten minutes.", func() {
			ui.TextInput(invitation).Password(true).Placeholder("Paste the invitation").OnSubmit(pair).Label("Invitation").Style(styleField, s.Width(250), s.Height(30), s.Padding(0, 11), s.Radius(9), s.Background(colStrip), s.BorderWidth(1), s.BorderColor(colOutline), s.FontSize(13))
			settingButton("Pair", pair)
		})
		ui.Show(func() bool { return problem.Get() != "" }, func() {
			ui.Text(problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed), s.Padding(4, 0, 12, 0))
		})
	})
}

func (a *app) hostSettings(h *pairedHost) {
	settingRow(h.address, func() string {
		switch h.state.Get() {
		case hostReady:
			site := h.site.info.Get()
			status := remoteRuntimeStatus(site.version, callosum.Version(), site.updatePending)
			names := []string{}
			for _, x := range a.assistants.Get() {
				if x.Host == h.address {
					names = append(names, x.Name)
				}
			}
			if len(names) == 0 {
				return "Connected. It has no assistants.\n" + status
			}
			return "Connected. Assistants: " + strings.Join(names, ", ") + "\n" + status
		case hostConnecting:
			return "Connecting"
		default:
			return cmp.Or(h.problem.Get(), "Offline")
		}
	}, func() {
		ui.Show(func() bool { return h.state.Get() == hostLocked || h.state.Get() == hostOffline }, func() {
			settingButton("Try again", func() { a.connect(h) })
		})
		settingField(h.name, "Name of "+h.address, "Name", a.saveHosts).Style(s.Width(150)).OnFocusLeave(a.saveHosts)
		confirmButton("Remove", "Remove from this Mac", func() { a.removeHost(h) })
	})
}

func (a *app) settingsFooter(page string) {
	if page != "assistants" {
		return
	}
	ui.DynamicOn(a.editingAssistant.Get, func(p *assistantEditor) {
		if p != nil {
			p.saveBar(a)
		}
	})
}
