package main

import (
	"path/filepath"
	"strings"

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
	ui.Shortcut(ui.Cmd, ui.KeyR, a.refresh)
	ui.Shortcut(ui.Cmd, ui.KeyB, func() { a.sidebarOpen.Set(!a.sidebarOpen.Peek()) })
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyR, a.toggleReview)
	ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch), s.TextColor(colText)).Children(func() {
		ui.Show(func() bool { return a.settings.Get() != "" }, a.settingsView, func() {
			ui.Show(a.sidebarOpen, a.sidebarView)
			a.mainView()
			ui.Show(a.reviewOpen, a.reviewView)
		})
	})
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
	ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(colCanvas)).Children(func() {
		ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.ZIndex(1), s.Align(s.Center), s.Gap(8), s.Dynamic(func() s.Attr {
			left := float32(14)
			if !a.sidebarOpen.Get() {
				left = max(bar.Get().Left, 14) + 8
			}
			return s.Padding(0, 10, 0, left)
		})).Children(func() {
			ui.Show(func() bool { return !a.sidebarOpen.Get() }, func() {
				iconButton(iconSidebar, "Show sidebar", 16, func() { a.sidebarOpen.Set(true) })
			})
			ui.Text(func() string {
				if c := a.current.Get(); c.assistant == "" {
					return c.title.Get()
				}
				return ""
			}).Style(s.FontSize(14), s.FontWeight(s.Medium), s.SingleLine(true), s.MinWidth(0))
			ui.Box().Style(s.Grow(1))
			ui.Show(func() bool { return !a.reviewOpen.Get() && a.current.Get().assistant == "" }, func() {
				iconButton(iconPanel, "Show review", 16, a.toggleReview)
			})
		})
		ui.Show(func() bool { return a.notice.Get() != "" }, func() {
			ui.Row().Style(s.Margin(0, 16, 8, 16), s.Padding(8, 8, 8, 14), s.Radius(10), s.Background(colStrip), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Text(a.notice).Selectable().Style(s.Grow(1), s.MinWidth(0), s.FontSize(13), s.TextColor(colSecondary))
				iconButton(iconClose, "Dismiss", 14, func() { a.notice.Set("") })
			})
		})
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.When(func() bool { return a.current.Get().assistant != "" }, s.Margin(-topBarHeight, 0, 0, 0))).Children(func() {
			ui.Dynamic(func() {
				c := a.current.Get()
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
			})
		})
	})
}

func (c *chat) isNew() bool { return c.assistant == "" && c.id.Get() == "" }

func (a *app) empty(c *chat) {
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(24)).Children(func() {
		if c.assistant != "" {
			ui.Text(func() string { return "Message " + c.title.Get() }).Style(s.FontSize(28), s.LetterSpacing(-0.2))
			return
		}
		if c.id.Peek() != "" {
			ui.Show(c.loading, func() { ui.Spinner().Style(square(18)) })
			return
		}
		ui.Icon(iconMark.get()).Style(square(48), s.TextColor(colFaint))
		ui.Text("What should we build?").Style(s.FontSize(28), s.LetterSpacing(-0.2))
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
	if t.prompt != "" {
		bubble(t.prompt)
	}
	if len(t.files) > 0 {
		ui.Text(strings.Join(t.files, ", ")).Style(s.AlignSelf(s.End), s.FontSize(12), s.TextColor(colMuted))
	}
	ui.For(t.steering, func(m string) string { return m }, bubble)
	ui.Row().Label("Work details").Style(s.Margin(18, 0, 0, 0), s.Align(s.Center), s.AlignSelf(s.Start), s.Gap(5), s.MaxWidth(contentWidth),
		s.TextColor(colMuted), s.Cursor(s.CursorPointer), s.Hover(s.TextColor(colSecondary))).OnClick(func() {
		if a.list != nil && a.list.Valid() {
			a.list.HoldPlace()
		}
		t.expanded.Set(!t.expanded.Peek())
	}).Children(func() {
		ui.Show(func() bool { return !t.done.Get() }, func() { ui.Spinner().Style(square(13)) })
		ui.Text(func() string { return t.heading(a.now.Get()) }).Style(s.FontSize(14), s.NoShrink(true))
		ui.Show(func() bool { return !t.done.Get() && len(t.steps.Get()) > 0 }, func() {
			ui.Text(func() string {
				steps := t.steps.Get()
				if len(steps) == 0 {
					return ""
				}
				return "· " + steps[len(steps)-1].label
			}).Style(s.FontSize(14), s.TextColor(colFaint), s.SingleLine(true), s.MinWidth(0))
		})
		sfIcon(iconForward, colMuted).Style(square(14), s.When(t.expanded, s.Rotate(90)))
	})
	ui.Show(t.expanded, func() { a.workView(t) })
	markdown.Stream(t.answer, t.done, a.md)
	ui.For(t.work, func(w runtime.ProjectWorkItem) string { return w.RunID }, func(w runtime.ProjectWorkItem) { a.workRow(c, w) })
	ui.Show(func() bool { return t.failure.Get() != "" }, func() {
		ui.Text(t.failure).Selectable().Style(s.FontSize(14), s.TextColor(colRed))
	})
	ui.Show(func() bool { return t.done.Get() && t.text.Get() != "" }, func() {
		ui.Row().Style(s.Margin(0, 0, 0, -6)).Children(func() {
			iconButton(iconCopy, "Copy answer", 16, func() {
				_, answer := split(t.text.Peek(), t.ends.Peek())
				a.ui.Clipboard().SetText(answer)
			})
		})
	})
}

func (a *app) workView(t *turn) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8), s.Padding(2, 0, 6, 14), s.BorderWidth(0, 0, 0, 1), s.BorderColor(colBorder)).Children(func() {
		ui.Show(func() bool { return t.updates() != "" }, func() { markdown.View(t.updates, a.md) })
		ui.For(t.steps, func(x step) string { return x.id }, func(x step) {
			color := colMuted
			if x.state == "failed" {
				color = colRed
			}
			ui.Text(x.label).Selectable().Style(s.FontSize(13), s.TextColor(color))
		})
		ui.Show(func() bool { return len(t.steps.Get()) == 0 && t.updates() == "" }, func() {
			ui.Text("No tools used").Style(s.FontSize(13), s.TextColor(colFaint))
		})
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

func projectName(dir string) string {
	if dir == "" {
		return "Choose project"
	}
	return filepath.Base(dir)
}
