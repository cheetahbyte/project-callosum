package main

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func (a *app) view() {
	c := ui.Current()
	a.ui = c
	a.applyTheme()
	vibrant := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		if vibrant.Get() {
			return s.Background(s.Transparent)
		}
		return s.Background(colCanvas)
	}))
	ui.Shortcut(ui.Cmd, ui.KeyComma, func() { a.openSettings("general") })
	ui.Shortcut(ui.Cmd, ui.KeyN, a.newChat)
	ui.Shortcut(ui.Cmd, ui.KeyO, a.addProject)
	ui.Shortcut(ui.Cmd, ui.KeyR, a.refresh)
	ui.Shortcut(ui.Cmd, ui.KeyB, a.toggleSidebar)
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyR, a.toggleReview)
	ui.Shortcut(ui.Cmd, ui.KeyJ, a.openTerminal)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.TextColor(colText), a.windowSurface()).Children(func() {
		ui.Show(func() bool { return a.settings.Get() != "" }, a.settingsView, func() {
			ui.Show(a.sidebarVisible, a.sidebarView)
			a.mainView()
			ui.Show(a.summaryBeside, a.summaryView)
			ui.Show(a.tabsOpen, a.tabsView)
		})
	})
	a.mountPalette()
	a.mountImageViewer()
	a.refresh()
	a.pollAssistants()
	a.pollQuestions()
	c.Post(func() {
		for _, h := range a.hosts.Peek() {
			a.connect(h)
		}
	})
	ui.Current().After(hostPoll, a.pollHosts)
}

func (a *app) mainView() {
	bar := ui.Current().TitleBar()
	ui.Column().Style(canvasSurface(a.sidebarVisible)).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.ZIndex(1), s.Align(s.Center), s.Gap(8), s.Dynamic(func() s.Attr {
			left := float32(14)
			if !a.sidebarVisible() {
				left = max(bar.Get().Left, 14) + 8
			}
			return s.Padding(0, 10, 0, left)
		})).Children(func() {
			ui.Show(func() bool { return !a.sidebarVisible() }, func() {
				iconButton(iconSidebar, "Show sidebar", 16, a.toggleSidebar)
			})
			ui.Text(func() string {
				if c := a.current.Get(); c.assistant == "" {
					return c.title.Get()
				}
				return ""
			}).Style(s.FontSize(14), s.FontWeight(s.Medium), s.SingleLine(true), s.MinWidth(0))
			a.chatPlace()
			a.chatMenu()
			ui.Box().Style(s.Grow(1))
			ui.Show(func() bool { return a.summarized() && !a.summaryBeside() }, a.summaryButton)
			ui.Show(func() bool { return !a.tabsOpen.Get() && !a.summaryBeside() && a.current.Get().assistant == "" }, func() {
				iconButton(iconPanel, "Show tabs", 16, a.toggleTabs)
			})
		})
		ui.Show(func() bool { return a.notice.Get() != "" }, func() {
			ui.Row().Style(s.Margin(0, 16, 8, 16), s.Padding(8, 8, 8, 14), s.Radius(10), s.Background(colStrip), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(a.notice).Selectable().Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(colSecondary))
				iconButton(iconClose, "Dismiss", 14, func() { a.notice.Set("") })
			})
		})
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.When(func() bool { return a.current.Get().assistant != "" }, s.Margin(-topBarHeight, 0, 0, 0))).Children(func() {
			ui.Dynamic(func() { a.currentView(a.current.Get()) })
		})
	})
}

func (a *app) currentView(c *chat) {
	if c.page != nil {
		a.overviewView(c.page)
		return
	}
	if c.records != nil {
		a.recordsView(c.records)
		return
	}
	if c.automations != nil {
		a.automationsView(c.automations)
		return
	}
	ui.Show(func() bool { return len(c.turns.Get()) > 0 }, func() { a.conversation(c) }, func() { a.empty(c) })
	if c.workRun != "" {
		a.readOnlyNote(c)
		return
	}
	if c.assistant != "" {
		a.messengerComposer(c)
		a.messengerHeader(c)
		return
	}
	a.composerView(c)
}

func (c *chat) isNew() bool { return c.assistant == "" && c.id.Get() == "" }

func (a *app) empty(c *chat) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(28)).Children(func() {
		if c.assistant != "" {
			ui.Text(func() string { return "Message " + c.title.Get() }).Style(s.FontSize(28), s.LetterSpacing(-0.2))
			return
		}
		if c.id.Peek() != "" {
			ui.Show(c.loading, func() { ui.Spinner().Style(square(18)) })
			return
		}
		ui.Icon(iconMark.get()).Style(square(48), s.TextColor(colFaint))
		ui.Dynamic(func() {
			line := s.Of(s.FontSize(28), s.LetterSpacing(-0.2))
			if c.place != nil {
				ui.Text("What should we build in " + a.projectName(c.place.project) + "?").Style(line)
				return
			}
			if d := a.destinationOf(c); d.Host != "" {
				ui.Text("What should we build on "+a.hostNamed(d.Host, d.HostName)+"?").Style(line, s.SingleLine(true), s.MaxWidth(s.Percent(90)))
				return
			}
			dir := a.project.Get()
			if dir == "" || a.isLoose(dir) {
				ui.Text("What should we build?").Style(line)
				return
			}
			ui.Row().Style(s.Gap(7), s.MaxWidth(s.Percent(90))).Children(func() {
				ui.Text("What should we build in").Style(line, s.NoShrink(true))
				ui.Row().Label("Change project").Role(ui.RoleButton).Tooltip("Change project").Style(s.MinWidth(0), s.Cursor(s.CursorPointer), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colFaint)).
					OnClick(func() { a.projectMenu.Set(true) }).Children(func() {
					ui.Text(a.projectName(dir)+"?").Style(line, s.SingleLine(true), s.MinWidth(0))
				})
			})
		})
	})
}

func (a *app) conversation(c *chat) {
	a.list = ui.List(c.turns, func(t *turn) int { return t.id }, func(t *turn, r ui.ListRow) {
		if c.assistant != "" {
			ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(5, 24), s.When(func() bool { return r.Index() == 0 }, s.Padding(headerRoom, 24, 5, 24))).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth)).Children(func() { a.messengerTurn(c, t, onCanvas) })
			})
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(16, 24, 24, 24)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(contentWidth), s.Gap(14)).Children(func() { a.turnView(c, t) })
		})
	}).FollowEnd()
	a.list.Label("Conversation").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
}

func bubble(text string) {
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
		ui.Text(text).Selectable().Style(s.MaxWidth(bubbleWidth), s.Padding(10, 16), s.Radius(20), s.Background(colBubble), s.FontSize(14), s.LineHeight(1.62))
	})
}

func (a *app) turnView(c *chat, t *turn) {
	dateView(t)
	a.promptView(c, t)
	a.sentAttachments(c, t)
	ui.For(t.steering, func(m string) string { return m }, bubble)
	ui.Show(func() bool { return !t.done.Get() }, func() { a.progressMessages(t) })
	ui.Row().Label("Work details").Style(s.When(t.done, s.Margin(35, 0, 6, 0)), s.Align(s.Center), s.AlignSelf(s.Start), s.Gap(7), s.MaxWidth(contentWidth),
		s.TextColor(colMuted), s.Cursor(s.CursorPointer), s.Hover(s.TextColor(colSecondary))).OnClick(func() {
		if a.list != nil && a.list.Valid() {
			a.list.HoldPlace()
		}
		t.expanded.Set(!t.expanded.Peek())
	}).Children(func() {
		ui.Show(func() bool { return !t.done.Get() }, func() { ui.Spinner().Label("Working").Style(square(15)) })
		ui.Text(func() string {
			if !t.done.Get() {
				if steps := t.steps.Get(); len(steps) > 0 {
					return steps[len(steps)-1].title()
				}
			}
			return t.heading(a.now.Get())
		}).Style(s.FontSize(14), s.SingleLine(true), s.MinWidth(0))
		iconView(iconForward, colMuted).Style(square(10), s.When(t.expanded, s.Rotate(90)))
	})
	ui.Show(t.expanded, func() { a.workView(t) })
	ui.Show(t.done, func() { markdown.View(t.answer, a.md) })
	a.replyFiles(c, t, onCanvas)
	ui.For(t.work, func(w runtime.ProjectWorkItem) string { return w.RunID }, func(w runtime.ProjectWorkItem) { a.workRow(c, w) })
	ui.Show(func() bool { return t.failure.Get() != "" }, func() {
		ui.Text(t.failure).Selectable().Style(s.FontSize(14), s.TextColor(colRed))
	})
	a.changedFiles(t)
	ui.Show(func() bool { return t.done.Get() && t.text.Get() != "" }, func() {
		last := func() bool { turns := c.turns.Get(); return len(turns) > 0 && turns[len(turns)-1] == t }
		ui.Row().Style(s.Margin(0, 0, 0, -6), s.Opacity(0), s.Hover(s.Opacity(1)), s.When(last, s.Opacity(1))).Children(func() {
			iconButton(iconCopy, "Copy answer", 16, func() {
				_, answer := split(t.text.Peek(), t.ends.Peek())
				a.ui.Clipboard().SetText(answer)
			})
		})
	})
}

func (a *app) progressMessages(t *turn) {
	starts := ui.NewMemoFunc(func() []int {
		return messages(t.text.Get(), t.ends.Get())
	}, slices.Equal)
	ui.For(starts, func(start int) int { return start }, func(start int) {
		markdown.Stream(func() string {
			part, _ := message(t.text.Get(), t.ends.Get(), start)
			return part
		}, func() bool {
			ends := t.ends.Get()
			return t.done.Get() || len(ends) > 0 && ends[len(ends)-1] > start
		}, a.md)
	})
}

func (a *app) workView(t *turn) {
	row := s.Of(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.MinHeight(24))
	details := func() {
		ui.For(t.steps, func(x step) step { return x }, func(x step) {
			ui.Row().Style(row).Children(func() { activityLabel(x, x.title()) })
		})
	}
	all := ui.NewSignal(false)
	ui.Column().Style(s.Width(s.Fill), s.Gap(6), s.Padding(0, 0, 6, 0)).Children(func() {
		ui.Show(func() bool { return !t.done.Get() || len(t.steps.Get()) == 1 }, details)
		ui.Show(func() bool { return t.done.Get() && len(t.steps.Get()) > 1 }, func() {
			ui.Row().Label("Steps").Role(ui.RoleButton).Style(row, s.Cursor(s.CursorPointer)).OnClick(func() { all.Set(!all.Peek()) }).Children(func() {
				ui.Dynamic(func() {
					steps := t.steps.Get()
					lead := steps[0]
					if i := slices.IndexFunc(steps, func(x step) bool { return x.tool == "edit" || x.tool == "write" }); i >= 0 {
						lead = steps[i]
					}
					activityLabel(step{tool: lead.tool}, summarize(steps))
				})
			})
			ui.Show(all, func() { ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(0, 0, 0, 22)).Children(details) })
		})
		ui.Show(func() bool { return len(t.steps.Get()) == 0 }, func() {
			ui.Text("No tools used").Style(s.FontSize(14), s.TextColor(colFaint))
		})
	})
}

// changedFiles names the files a finished turn wrote with its tools.
func (a *app) changedFiles(t *turn) {
	ui.Show(func() bool { return t.done.Get() && len(t.changed.Get()) > 0 }, func() {
		ui.Dynamic(func() {
			files := t.changed.Get()
			title := "Edited " + filepath.Base(files[0])
			if len(files) > 1 {
				title = fmt.Sprintf("Edited %d files", len(files))
			}
			ui.Column().Label("Changed files of this answer").Style(s.Width(s.Fill), s.Radius(11), s.BorderWidth(1), s.BorderColor(colEdge), s.Overflow(s.Clip)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Height(66), s.Padding(0, 12), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Box().Style(square(40), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Background(colStrip)).Children(func() {
						iconView(iconChanges, colSecondary).Style(square(20))
					})
					ui.Text(title).Style(s.FontSize(14), s.FontWeight(s.Medium), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					ui.Row().Label("View changes").Role(ui.RoleButton).Style(s.Height(28), s.Padding(0, 9), s.Radius(10), s.NoShrink(true), s.Align(s.Center),
						s.BorderWidth(1), s.BorderColor(colEdge), s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver))).OnClick(a.showReview).Children(func() {
						ui.Text("View changes").Style(s.FontSize(13))
					})
				})
				if len(files) > 1 {
					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(colEdge))
					for _, file := range files[:min(len(files), shownFiles)] {
						ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Padding(0, 12), s.Align(s.Center)).Children(func() { pathText(file) })
					}
					if more := len(files) - shownFiles; more > 0 {
						ui.Textf("and %d more", more).Style(s.FontSize(13), s.TextColor(colMuted), s.Padding(4, 12, 12, 12))
					}
				}
			})
		})
	})
}

const shownFiles = 8

// pathText is a path whose folders step back behind the name of the file.
func pathText(path string) {
	dir, name := filepath.Split(path)
	ui.Row().Tooltip(path).Style(s.Grow(1), s.MinWidth(0)).Children(func() {
		if dir != "" {
			ui.Text(dir).Style(s.FontSize(14), s.TextColor(colMuted), s.SingleLine(true), s.MinWidth(0))
		}
		ui.Text(name).Style(s.FontSize(14), s.TextColor(colText), s.SingleLine(true), s.NoShrink(true))
	})
}

func (a *app) chatMenu() {
	saved := func() bool { c := a.current.Get(); return c.assistant == "" && c.id.Get() != "" }
	ui.Show(saved, func() {
		open := ui.NewSignal(false)
		button := ui.Box().Label("Chat actions").Tooltip("Chat actions").Style(styleIconButton, s.Width(22), s.Margin(0, 0, 0, -6)).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
			iconView(iconForward, colMuted).Style(square(9), s.Rotate(90))
		})
		ui.PopoverBase(button, open, func(panel ui.Element) {
			panel.Style(stylePopover, s.Width(210))
			c := a.current.Peek()
			action := func(label string, run func()) {
				menuItem(label, false, func() {
					open.Set(false)
					run()
				})
			}
			pin := "Pin chat"
			if slices.Contains(a.pinned.Peek(), chatKey(c.host, c.id.Peek())) {
				pin = "Unpin chat"
			}
			action(pin, func() { a.togglePin(chatKey(c.host, c.id.Peek())) })
			if a.filesElsewhere(c) == "" {
				action("View changes", a.showReview)
				action("Open terminal", a.openTerminal)
			}
			if dir := a.workspace(); c.host == "" && dir != "" && a.system.reveal != nil {
				action("Show folder in Finder", func() { a.system.reveal(dir) })
			}
		}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 6})
	})
}

func (a *app) readOnlyNote(c *chat) {
	h := a.host(c.host)
	ui.Text(func() string {
		if h == nil {
			return "This work ran on another host. Ask its assistant to continue it."
		}
		return "This work ran on " + h.title() + ". Ask its assistant to continue it."
	}).Style(s.AlignSelf(s.Center), s.Padding(12, 24, 22, 24), s.FontSize(13), s.TextColor(colMuted))
}

func activityLabel(x step, title string) {
	glyph := iconTerminal
	switch x.tool {
	case "read":
		glyph = iconFolder
	case "edit", "write":
		glyph = iconPencil
	case "grep", "find", "list":
		glyph = iconSearch
	case "ask_user":
		glyph = iconQuestion
	}
	color := colMuted
	if x.state == "failed" {
		color = colRed
	}
	iconView(glyph, color).Style(square(15))
	ui.Text(title).Tooltip(cmp.Or(x.label, title)).Style(s.FontSize(14), s.TextColor(color), s.SingleLine(true), s.MinWidth(0))
}

func (a *app) tabsCrowd() bool {
	return a.tabsOpen.Get() && a.ui.Size().Get().Width < sidebarWidth+reviewWidth+minChatWidth
}
func (a *app) sidebarVisible() bool { return a.sidebarOpen.Get() && !a.tabsCrowd() }
func (a *app) toggleSidebar() {
	show := !a.sidebarVisible()
	if show && a.tabsCrowd() {
		a.tabsOpen.Set(false)
	}
	a.sidebarOpen.Set(show)
}
