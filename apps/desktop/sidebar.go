package main

import (
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func iconButton(i *icon, label string, size float32, click func()) ui.Element {
	return ui.Box().Label(label).Tooltip(label).Style(styleIconButton).OnClick(click).Children(func() {
		sfIcon(i, colMuted).Style(square(size))
	})
}

// sidebarSurface shows the window's material under a tint, or a plain color
// without one.
func (a *app) sidebarSurface() s.Attr {
	vibrant := ui.Current().Vibrancy()
	return s.Of(s.Width(sidebarWidth), s.NoShrink(true), s.Height(s.Fill), s.BorderWidth(0, 1, 0, 0), s.BorderColor(colBorder), s.Dynamic(func() s.Attr {
		if vibrant.Get() && a.prefs.glass.Get() {
			return s.Background(colGlass)
		}
		return s.Background(colSidebar)
	}))
}

func (a *app) sidebarView() {
	bar := ui.Current().TitleBar()
	ui.Column().Style(a.sidebarSurface()).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.Align(s.Center), s.Gap(8),
			s.Dynamic(func() s.Attr { return s.Padding(0, 8, 0, max(bar.Get().Left, 14)+8) })).Children(func() {
			iconButton(iconSidebar, "Hide sidebar", 16, func() { a.sidebarOpen.Set(false) })
			ui.Box().Style(s.Grow(1))
			a.historyButton(iconBack, "Back", -1)
			a.historyButton(iconForward, "Forward", 1)
		})
		ui.Row().Style(s.Width(s.Fill), s.Height(46), s.NoShrink(true), s.Padding(0, 8, 0, 16), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("Callosum").Style(s.FontSize(18), s.FontWeight(s.Semibold), s.LetterSpacing(-0.3), s.TextColor(colText))
			ui.Box().Style(s.Grow(1))
			iconButton(iconRefresh, "Refresh", 16, a.refresh)
			iconButton(iconSearch, "Search chats", 16, func() {
				a.searchOpen.Set(!a.searchOpen.Peek())
				a.query.Set("")
			})
		})
		ui.Show(a.searchOpen, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(0, 8, 8, 8), s.NoShrink(true)).Children(func() {
				ui.TextInput(a.query).Placeholder("Search chats").Label("Search").Style(s.Width(s.Fill), s.Height(32), s.Padding(0, 10),
					s.Radius(10), s.FontSize(14), s.Background(colSelected), s.BorderWidth(0)).Focus()
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(8, 8, 0, 8), s.Gap(1), s.NoShrink(true)).Children(func() {
			ui.Row().Label("New chat").Style(styleRow, s.When(func() bool { return a.current.Get().isNew() }, styleRowSelected)).OnClick(a.newChat).Children(func() {
				sfIcon(iconNewChat, colText).Style(square(16))
				ui.Text("New chat").Style(styleRowText)
			})
			ui.For(a.assistants, assistant.key, a.assistantRow)
			ui.For(a.hosts, func(h *pairedHost) string { return h.address }, a.hostRow)
			ui.Row().Label("Code Review").Style(styleRow, s.When(a.reviewOpen, s.TextColor(colText))).OnClick(a.toggleReview).Children(func() {
				sfIcon(iconReview, colText).Style(square(16))
				ui.Text("Code Review").Style(styleRowText)
			})
		})
		ui.ScrollView().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 8, 16, 8), s.Gap(1)).Children(a.sidebarLists)
		})
		ui.Box().Style(s.Width(s.Fill), s.Padding(8), s.NoShrink(true)).Children(func() {
			ui.Row().Label("Settings").Role(ui.RoleButton).Tooltip("Settings (⌘,)").Style(styleRow).OnClick(func() { a.openSettings("general") }).Children(func() {
				sfIcon(iconSettings, colText).Style(square(16))
				ui.Text("Settings").Style(styleRowText)
			})
		})
	})
}

func (a *app) historyButton(i *icon, label string, by int) {
	iconButton(i, label, 16, func() { a.move(by) }).Style(s.When(func() bool {
		to := a.position.Get() + by
		return to < 0 || to >= len(a.history)
	}, s.TextColor(colOutline)))
}

func section(title string) {
	ui.Text(title).Style(s.FontSize(14), s.TextColor(colMuted), s.Padding(16, 8, 7, 8))
}

func threadKey(t projectThread) string { return t.ID }

func (a *app) sidebarLists() {
	pinned := ui.NewMemoFunc(a.pinnedThreads, slices.Equal)
	recent := ui.NewMemoFunc(a.matching, slices.Equal)
	ui.Show(func() bool { return len(pinned.Get()) > 0 }, func() {
		section("Pinned")
		ui.For(pinned, threadKey, func(t projectThread) { a.threadRow(t, iconChat, 8) })
	})
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(14, 0, 4, 8), s.Gap(4), s.TextColor(colMuted)).Children(func() {
		ui.Row().Label("Projects").Style(s.Align(s.Center), s.Gap(4), s.Grow(1), s.Cursor(s.CursorPointer)).OnClick(func() {
			a.projectsOpen.Set(!a.projectsOpen.Peek())
		}).Children(func() {
			ui.Text("Projects").Style(s.FontSize(14))
			sfIcon(iconForward, colMuted).Style(square(13), s.When(a.projectsOpen, s.Rotate(90)))
		})
		iconButton(iconPlus, "Add project", 15, a.addProject)
	})
	ui.Show(a.projectsOpen, func() {
		ui.For(a.projects, func(dir string) string { return dir }, a.projectRow)
	})
	section("Recents")
	ui.For(recent, threadKey, func(t projectThread) { a.threadRow(t, nil, 8) })
	ui.Show(func() bool { return len(recent.Get()) == 0 }, func() {
		ui.Text("No chats").Style(s.FontSize(14), s.TextColor(colFaint), s.Padding(4, 8))
	})
}

const projectChats = 5

func (a *app) projectRow(dir string) {
	hovered, all := ui.NewSignal(false), ui.NewSignal(false)
	open := func() bool { return slices.Contains(a.expanded.Get(), dir) }
	name := filepath.Base(dir)
	ui.Row().Label("Project " + name).Tooltip(dir).Style(styleRow).OnHover(func(on bool) { hovered.Set(on) }).OnClick(func() { a.toggleProject(dir) }).Children(func() {
		ui.Show(open, func() { sfIcon(iconOpened, colText).Style(square(16)) }, func() { sfIcon(iconFolder, colText).Style(square(16)) })
		ui.Text(name).Style(styleRowText)
		ui.Show(hovered, func() {
			ui.Box().Label("New chat in "+name).Tooltip("New chat in "+name).Style(square(20), s.Align(s.Center), s.Justify(s.Center), s.TextColor(colMuted), s.Hover(s.TextColor(colText))).
				OnClick(func() { a.selectProject(dir) }).Children(func() { sfIcon(iconNewChat, colText).Style(square(15)) })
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
	ui.Row().Style(styleRow, s.Padding(0, 8, 0, indent), s.When(func() bool { return a.current.Get().id.Get() == t.ID }, styleRowSelected)).
		OnHover(func(on bool) { hovered.Set(on) }).
		OnClick(func() { a.open(t) }).Children(func() {
		if lead != nil {
			sfIcon(lead, colText).Style(square(16))
		}
		ui.Text(t.Title).Style(styleRowText)
		ui.Show(func() bool { return !hovered.Get() && a.working(t.ID) }, func() {
			ui.Spinner().Style(square(13))
		})
		ui.Show(hovered, func() {
			ui.Box().Label("Pin or unpin").Style(square(20), s.Align(s.Center), s.Justify(s.Center), s.TextColor(colMuted), s.Hover(s.TextColor(colText))).
				OnClick(func() { a.togglePin(t.ID) }).Children(func() { sfIcon(iconPin, colText).Style(square(14)) })
		})
	})
}

// working follows the threads, which change when a chat gets its ID.
func (a *app) working(id string) bool {
	a.threads.Get()
	c := a.chats[id]
	return c != nil && c.live.Get() != nil
}
