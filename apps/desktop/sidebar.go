package main

import (
	"cmp"
	"path/filepath"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func iconButton(i *icon, label string, size float32, click func()) ui.Element {
	return ui.Box().Label(label).Tooltip(label).Style(styleIconButton).OnClick(click).Children(func() {
		iconView(i, colMuted).Style(square(size))
	})
}

// windowSurface is under the sidebar and the round corners of the canvas: the
// window's material under a tint, or a plain color without one.
func (a *app) windowSurface() s.Attr {
	vibrant := ui.Current().Vibrancy()
	return s.Dynamic(func() s.Attr {
		if vibrant.Get() && a.prefs.glass.Get() {
			return s.Background(colGlass)
		}
		return s.Background(colSidebar)
	})
}

func canvasSurface(beside func() bool) s.Attr {
	return s.Of(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(colCanvas), s.Overflow(s.Clip),
		s.When(beside, s.Radius(canvasRadius, 0, 0, canvasRadius), s.BorderWidth(0, 0, 0, 0.5), s.BorderColor(colBorder)))
}

var styleSidebar = s.Of(s.Width(sidebarWidth), s.NoShrink(true), s.Height(s.Fill))

func (a *app) sidebarView() {
	bar := ui.Current().TitleBar()
	active := ui.NewSignal(false)
	activity := func() bool { return active.Get() && !a.searchOpen.Get() }
	ui.Column().Style(styleSidebar).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.Align(s.Center), s.Gap(8),
			s.Dynamic(func() s.Attr { return s.Padding(0, 8, 0, max(bar.Get().Left, 14)+8) })).Children(func() {
			iconButton(iconSidebar, "Hide sidebar", 16, func() { a.sidebarOpen.Set(false) })
			ui.Box().Style(s.Grow(1))
			a.historyButton(iconBack, "Back", -1)
			a.historyButton(iconForward, "Forward", 1)
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(46), s.NoShrink(true), s.Padding(0, 8, 0, 16), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Callosum").Style(s.FontSize(18), s.FontWeight(s.Semibold), s.LetterSpacing(-0.3), s.TextColor(colSecondary))
			ui.Box().Style(s.Grow(1))
			ui.Box().Label("Activity view").Tooltip("Activity view").AccessSelected(active).Style(styleIconButton, s.Radius(14), s.When(active, s.Background(colBadge), s.Hover(s.Background(colBadge)))).
				OnClick(func() { active.Set(!active.Peek()) }).Children(func() {
				ui.Show(active, func() { iconView(iconFilter, colActive).Style(square(16)) }, func() { iconView(iconFilter, colMuted).Style(square(16)) })
			})
			iconButton(iconSearch, "Search chats", 16, a.toggleChatSearch)
		})
		ui.Show(a.searchOpen, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, 8, 8, 8), s.NoShrink(true)).Children(func() {
				ui.TextInput(a.query).OnTextKey(func(k ui.TextKey) bool {
					if k.Key != ui.KeyEscape {
						return false
					}
					a.toggleChatSearch()
					return true
				}).Placeholder("Search chats").Label("Search").Style(styleField, s.Width(s.Fill), s.Height(32), s.Padding(0, 10),
					s.Radius(10), s.FontSize(14), s.Background(colSelected), s.BorderWidth(0)).Focus()
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(8, 8, 0, 8), s.Gap(1), s.NoShrink(true)).Children(func() {
			ui.Row().Label("New chat").Style(styleRow).OnClick(a.newChat).Children(func() {
				iconView(iconNewChat, colText).Style(square(16))
				ui.Text("New chat").Style(styleRowText)
			})
			a.recordsRow(a.today, iconToday)
			a.recordsRow(a.feedback, iconFeedback)
			a.recordsRow(a.automations, iconBolt)
			ui.For(a.assistants, assistant.key, a.assistantRow)
			ui.For(a.hosts, func(h *pairedHost) string { return h.address }, a.hostRow)
		})
		ui.Box().Style(s.Height(1), s.NoShrink(true))
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 8, 16, 8), s.Gap(1)).Children(func() {
				a.sidebarReview()
				ui.Show(activity, a.sidebarActivity, a.sidebarLists)
			})
		})
		ui.Box().Style(s.Width(s.Fill), s.Padding(8), s.NoShrink(true)).Children(func() {
			a.runtimeUpdateIndicator()
			ui.Row().Label("Settings").Role(ui.RoleButton).Tooltip("Settings (⌘,)").Style(styleRow).OnClick(func() { a.openSettings("general") }).Children(func() {
				accountFace()
				ui.Text(accountName).Style(styleRowText, s.TextColor(colMuted))
			})
		})
	})
}

func (a *app) sidebarActivity() {
	group := func(title string, belongs func(projectThread) bool) {
		threads := ui.NewMemoFunc(func() []projectThread {
			return slices.DeleteFunc(slices.Clone(a.threads.Get()), func(t projectThread) bool { return !belongs(t) })
		}, slices.Equal)
		ui.Show(func() bool { return len(threads.Get()) > 0 }, func() {
			section(title)
			ui.For(threads, threadKey, func(t projectThread) { a.threadRow(t, nil, 8) })
		})
	}
	group("Priority", func(t projectThread) bool { return a.activityStatus(t) != "" })
	for _, title := range []string{"Today", "Yesterday", "Previous 7 days", "Earlier"} {
		group(title, func(t projectThread) bool {
			return a.activityStatus(t) == "" && ageGroup(t.Updated, a.now.Get()) == title
		})
	}
	ui.Show(func() bool { return len(a.threads.Get()) == 0 }, func() {
		ui.Text("No chats").Style(s.FontSize(14), s.TextColor(colFaint), s.Padding(21, 8, 8, 8))
	})
}

func ageGroup(at, now time.Time) string {
	switch days := daysBefore(at.Local(), now.Local()); {
	case days <= 0:
		return "Today"
	case days == 1:
		return "Yesterday"
	case days < 7:
		return "Previous 7 days"
	default:
		return "Earlier"
	}
}

const (
	waitingStatus = "Waiting for your answer"
	workingStatus = "Working now"
)

func (a *app) activityStatus(t projectThread) string {
	if t.Host == "" && slices.ContainsFunc(a.questions.Get(), func(q *question) bool {
		return q.ConversationID == t.ID || q.CodingConversationID == t.ID
	}) {
		return waitingStatus
	}
	if !t.Progress.LastActivity.IsZero() || a.working(t.key()) {
		return workingStatus
	}
	return ""
}

func (a *app) historyButton(i *icon, label string, by int) {
	iconButton(i, label, 12, func() { a.move(by) }).Style(s.When(func() bool {
		to := a.position.Get() + by
		return to < 0 || to >= len(a.history)
	}, s.TextColor(colOutline)))
}

func section(title string) {
	ui.Text(title).Style(s.FontSize(14), s.TextColor(colMuted), s.Padding(21, 8, 8, 8))
}

func threadKey(t projectThread) string { return t.key() }

func sidebarHeading(title string, open *ui.Signal[bool], action func()) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(17, 0, 2, 8), s.Gap(4), s.TextColor(colMuted)).Children(func() {
		ui.Row().Label(title).Role(ui.RoleButton).Style(s.Align(s.Center), s.Height(26), s.Gap(4), s.Grow(1), s.Cursor(s.CursorPointer)).OnClick(func() {
			open.Set(!open.Peek())
		}).Children(func() {
			ui.Text(title).Style(s.FontSize(14))
			iconView(iconForward, colMuted).Style(square(10), s.When(open, s.Rotate(90)))
		})
		if action != nil {
			action()
		}
	})
}

func (a *app) sidebarLists() {
	pinned := ui.NewMemoFunc(a.pinnedThreads, slices.Equal)
	recent := ui.NewMemoFunc(a.matching, slices.Equal)
	ui.Show(func() bool { return len(pinned.Get()) > 0 }, func() {
		section("Pinned")
		ui.For(pinned, threadKey, func(t projectThread) { a.threadRow(t, iconChat, 8) })
	})
	sidebarHeading("Projects", a.projectsOpen, func() {
		iconButton(iconPlus, "Add project", 15, a.addProject)
	})
	ui.Show(a.projectsOpen, func() {
		ui.For(a.projects, func(dir string) string { return dir }, a.projectRow)
	})
	ui.Show(a.searchOpen, func() {
		section("Recents")
	}, func() {
		sidebarHeading("Recents", a.recentsOpen, nil)
	})
	ui.Show(func() bool { return a.searchOpen.Get() || a.recentsOpen.Get() }, func() {
		ui.For(recent, threadKey, func(t projectThread) { a.threadRow(t, nil, 8) })
		ui.Show(func() bool { return len(recent.Get()) == 0 }, func() {
			ui.Text(func() string {
				if a.query.Get() != "" {
					return "No matching chats"
				}
				return "No chats"
			}).Style(s.FontSize(14), s.TextColor(colFaint), s.Padding(4, 8))
		})
	})
}

const projectChats = 5

func (a *app) projectRow(dir string) {
	hovered, all := ui.NewSignal(false), ui.NewSignal(false)
	open := func() bool { return slices.Contains(a.expanded.Get(), dir) }
	name := filepath.Base(dir)
	shown := func() bool { p := a.current.Get().page; return p != nil && p.project == dir }
	ui.Row().Label("Project "+name).Tooltip(dir).Style(styleRow, s.When(shown, styleRowSelected)).OnHover(func(on bool) { hovered.Set(on) }).OnClick(func() { a.showOverview(dir) }).Children(func() {
		ui.Box().Label("Chats of " + name).Tooltip("Show or hide chats").Style(square(16)).OnClick(func() { a.toggleProject(dir) }).Children(func() {
			ui.Show(open, func() { iconView(iconOpened, colSecondary).Style(square(16)) }, func() { iconView(iconFolder, colSecondary).Style(square(16)) })
		})
		ui.Text(name).Style(styleRowText)
		ui.Show(hovered, func() {
			ui.Box().Label("New chat in "+name).Tooltip("New chat in "+name).Style(square(20), s.Align(s.Center), s.Justify(s.Center), s.TextColor(colMuted), s.Hover(s.TextColor(colText))).
				OnClick(func() { a.selectProject(dir) }).Children(func() { iconView(iconNewChat, colText).Style(square(15)) })
		})
	})
	ui.Show(open, func() {
		chats := ui.NewMemoFunc(func() []projectThread {
			return slices.DeleteFunc(slices.Clone(a.threads.Get()), func(t projectThread) bool { return t.Project != dir })
		}, slices.Equal)
		shown := ui.NewMemoFunc(func() []projectThread {
			if list := chats.Get(); !all.Get() && len(list) > projectChats {
				return list[:projectChats]
			}
			return chats.Get()
		}, slices.Equal)
		ui.Column().Style(s.Width(s.Fill), s.Gap(1), s.Padding(0, 0, 8, 0)).Children(func() {
			ui.For(shown, threadKey, func(t projectThread) { a.threadRow(t, nil, projectIndent) })
			ui.Show(func() bool { return len(chats.Get()) > projectChats }, func() {
				ui.Row().Style(styleRow, s.Padding(0, 8, 0, projectIndent), s.TextColor(colMuted)).OnClick(func() { all.Set(!all.Peek()) }).Children(func() {
					ui.Text(func() string {
						if all.Get() {
							return "Show less"
						}
						return "Show more"
					}).Style(styleRowText)
				})
			})
			ui.Show(func() bool { return len(chats.Get()) == 0 }, func() {
				ui.Text("No chats").Style(s.FontSize(14), s.TextColor(colFaint), s.Padding(5, 8, 5, projectIndent))
			})
		})
	})
}

func (a *app) threadRow(t projectThread, lead *icon, indent float32) {
	hovered := ui.NewSignal(false)
	ui.Row().Style(styleRow, s.Padding(0, 8, 0, indent), s.When(func() bool { c := a.current.Get(); return c.id.Get() == t.ID && c.host == t.Host }, styleRowSelected)).
		OnHover(func(on bool) { hovered.Set(on) }).
		OnClick(func() {
			if a.searchOpen.Peek() {
				a.toggleChatSearch()
			}
			a.open(t)
		}).Children(func() {
		if lead != nil {
			iconView(lead, colText).Style(square(16))
		}
		ui.Text(t.Title).Tooltip(cmp.Or(t.OriginalTitle, t.Title)).Style(styleRowText)
		if t.Host != "" {
			ui.Show(func() bool { return !hovered.Get() }, func() {
				ui.Text(func() string { return a.threadPlace(t) }).Style(s.FontSize(12), s.TextColor(colFaint), s.SingleLine(true), s.MaxWidth(90))
			})
		}
		status := func() string { return a.activityStatus(t) }
		ui.Show(func() bool { return !hovered.Get() && status() == waitingStatus }, func() {
			ui.Box().Label(waitingStatus).Tooltip(waitingStatus).Style(square(8), s.Margin(0, 3, 0, 0), s.Radius(4), s.Background(colUnread))
		})
		ui.Show(hovered, func() {
			ui.Box().Label("Pin or unpin").Style(square(20), s.Align(s.Center), s.Justify(s.Center), s.TextColor(colMuted), s.Hover(s.TextColor(colText))).
				OnClick(func() { a.togglePin(t.key()) }).Children(func() { iconView(iconPin, colText).Style(square(14)) })
		})
		ui.Show(func() bool { return status() == workingStatus }, func() {
			ui.Spinner().Label(workingStatus).Tooltip(func() string {
				if t.Progress.LastActivity.IsZero() || !hovered.Get() {
					return workingStatus
				}
				return progressLabel(t.Progress, time.Now())
			}).Style(square(13))
		})
	})
}

// working follows the threads, which change when a chat gets its ID.
func (a *app) working(key string) bool {
	a.threads.Get()
	c := a.chats[key]
	return c != nil && c.live.Get() != nil
}

func (a *app) toggleChatSearch() {
	if a.settings.Peek() != "" {
		return
	}
	opening := !a.sidebarOpen.Peek() || !a.searchOpen.Peek()
	a.sidebarOpen.Set(true)
	a.searchOpen.Set(opening)
	a.query.Set("")
	if !opening && a.composer.Valid() {
		a.composer.Focus()
	}
}
