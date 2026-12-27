package main

import (
	"slices"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type tabKind int

const (
	tabNew tabKind = iota
	tabChanges
	tabTerminal
	tabSide
)

// tab is one of the tabs beside a chat. A terminal keeps running while another
// tab, another chat or no tab is shown.
type tab struct {
	kind tabKind
	dir  string
	term *terminal.Terminal
	side *chat
}

func (t *tab) title() string {
	switch t.kind {
	case tabChanges:
		return "Changes"
	case tabTerminal:
		return "Terminal"
	case tabSide:
		return "Side chat"
	default:
		return "New tab"
	}
}

// label names the tab itself for assistive technology, apart from what opens one.
func (t *tab) label() string {
	if t.kind == tabNew {
		return "Empty tab"
	}
	return t.title() + " tab"
}

func (t *tab) icon() *icon {
	switch t.kind {
	case tabChanges:
		return iconChanges
	case tabTerminal:
		return iconTerminal
	case tabSide:
		return iconSide
	default:
		return iconPlus
	}
}

func (a *app) toggleTabs() {
	if a.tabsOpen.Peek() {
		a.tabsOpen.Set(false)
		return
	}
	c := a.current.Peek()
	if len(c.tabs.Peek()) == 0 {
		a.addTab(c, &tab{})
	}
	a.tabsOpen.Set(true)
	a.loadShownChanges()
}

// loadShownChanges reads the changes if their tab is the one shown.
func (a *app) loadShownChanges() {
	if t := a.current.Peek().tab.Peek(); t != nil && t.kind == tabChanges {
		a.loadReview()
	}
}

// addTab shows t in place of the page that offers what to open, if shown.
func (a *app) addTab(c *chat, t *tab) {
	tabs := slices.Clone(c.tabs.Peek())
	if i := slices.Index(tabs, c.tab.Peek()); i >= 0 && tabs[i].kind == tabNew {
		tabs[i] = t
	} else {
		tabs = append(tabs, t)
	}
	c.tabs.Set(tabs)
	c.tab.Set(t)
}

func (a *app) closeTab(c *chat, t *tab) {
	i := slices.Index(c.tabs.Peek(), t)
	if i < 0 {
		return
	}
	tabs := slices.Delete(slices.Clone(c.tabs.Peek()), i, i+1)
	c.tabs.Set(tabs)
	if c.tab.Peek() == t {
		c.tab.Set(nil)
		if len(tabs) > 0 {
			c.tab.Set(tabs[min(i, len(tabs)-1)])
		}
	}
	if len(tabs) == 0 && a.current.Peek() == c {
		a.tabsOpen.Set(false)
	}
	if t.term != nil {
		a.terminals = slices.DeleteFunc(a.terminals, func(x *terminal.Terminal) bool { return x == t.term })
		go func() { _ = t.term.Close() }()
	}
	a.loadShownChanges()
}

// changesShown reports whether the uncommitted changes are on screen.
func (a *app) changesShown() bool {
	t := a.current.Get().tab.Get()
	return a.tabsOpen.Get() && t != nil && t.kind == tabChanges
}

func (a *app) toggleReview() {
	if a.changesShown() {
		a.tabsOpen.Set(false)
		return
	}
	a.showReview()
}

func (a *app) showReview() {
	c := a.current.Peek()
	if i := slices.IndexFunc(c.tabs.Peek(), func(t *tab) bool { return t.kind == tabChanges }); i >= 0 {
		c.tab.Set(c.tabs.Peek()[i])
	} else {
		a.addTab(c, &tab{kind: tabChanges})
	}
	a.tabsOpen.Set(true)
	a.loadReview()
}

// openTerminal shows the terminal of the chat, starting its first one.
func (a *app) openTerminal() {
	c := a.current.Peek()
	if i := slices.IndexFunc(c.tabs.Peek(), func(t *tab) bool { return t.kind == tabTerminal }); i >= 0 {
		c.tab.Set(c.tabs.Peek()[i])
		a.tabsOpen.Set(true)
		return
	}
	a.newTerminal()
}

func (a *app) newTerminal() {
	c, t := a.current.Peek(), &tab{kind: tabTerminal, dir: a.workspace()}
	if place := a.filesElsewhere(c); place != "" {
		a.notice.Set("This chat works on " + place + ". A terminal here would open on this Mac instead.")
		return
	}
	window, rt := a.ui, a.back.runtime(t.dir)
	go func() {
		release, err := rt.HoldWorkspace(a.ctx)
		window.Post(func() {
			if a.ctx.Err() != nil || a.current.Peek() != c || a.workspace() != t.dir {
				if release != nil {
					release()
				}
				return
			}
			if err != nil {
				a.notice.Set("Could not hold the terminal workspace: " + err.Error())
				return
			}
			a.startTerminal(c, t, release)
		})
	}()
}

func (a *app) startTerminal(c *chat, t *tab, release func()) {
	window := a.ui
	term, err := terminal.New(terminal.Options{
		Command: a.shell, Dir: t.dir, ShellIntegration: true, Transparent: true, Padding: terminal.Padding{X: 12, Y: 8},
		OnExit: func(code int) {
			release()
			if code == 0 && a.ctx.Err() == nil {
				window.Post(func() { a.closeTab(c, t) })
			}
		},
	})
	if err != nil {
		release()
		a.notice.Set("Could not open a terminal: " + err.Error())
		return
	}
	t.term = term
	a.terminals = append(a.terminals, term)
	a.addTab(c, t)
	a.tabsOpen.Set(true)
}

func (a *app) tabsView() {
	size := ui.Current().Size()
	ui.Column().Style(s.Dynamic(func() s.Attr { return s.Width(reviewSpace(size.Get().Width)) }),
		s.NoShrink(true), s.Height(s.Fill), s.Background(colCanvas), s.BorderWidth(0, 0, 0, 0.5), s.BorderColor(colBorder)).Children(func() {
		ui.DynamicOn(a.current.Get, func(c *chat) {
			a.tabBar(c)
			hairline()
			ui.DynamicOn(c.tab.Get, func(t *tab) {
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
					switch {
					case t == nil || t.kind == tabNew:
						a.newTabPage(c)
					case t.kind == tabSide:
						a.sideView(t.side)
					case t.kind == tabTerminal:
						terminal.View(t.term).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Focus()
					default:
						a.reviewView()
					}
				})
			})
		})
	})
}

func hairline() {
	ui.Box().Style(s.Width(s.Fill), s.Height(0.5), s.NoShrink(true), s.Background(colBorder))
}

func (a *app) tabBar(c *chat) {
	ui.Row().DragWindow().Style(s.Width(s.Fill), s.Height(topBarHeight), s.NoShrink(true), s.Padding(0, 10, 0, 8), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.For(c.tabs, func(t *tab) *tab { return t }, func(t *tab) {
			shown := func() bool { return c.tab.Get() == t }
			ui.Row().Label(t.label()).Role(ui.RoleButton).AccessSelected(shown).Tooltip(t.dir).Style(s.Height(28), s.Width(230), s.MinWidth(44), s.Padding(0, 6, 0, 10), s.Gap(7), s.Radius(9), s.Align(s.Center),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(colOver)), s.When(shown, s.Background(colControl), s.Hover(s.Background(colControl)))).OnClick(func() {
				if t.side != nil {
					a.showSide(c, t.side)
					return
				}
				c.tab.Set(t)
				a.loadShownChanges()
			}).Children(func() {
				iconView(t.icon(), colText).Style(square(15))
				ui.Text(t.title()).Style(s.FontSize(14), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				iconButton(iconClose, "Close "+t.label(), 10, func() { a.closeTab(c, t) }).Style(square(20))
			})
		})
		iconButton(iconPlus, "New tab", 14, func() { a.addTab(c, &tab{}) })
		ui.Box().Style(s.Grow(1))
		iconButton(iconPanel, "Hide tabs", 16, a.toggleTabs).Style(s.Radius(14), s.Background(colControl))
	})
}

func (a *app) newTabPage(c *chat) {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(24)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(420), s.Gap(10)).Children(func() {
			ui.Text("Open").Style(s.FontSize(14), s.TextColor(colMuted))
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				card := func(i *icon, title string, open func()) {
					ui.Column().Label("Open "+title).Role(ui.RoleButton).Style(s.Grow(1), s.Basis(0), s.Height(88), s.Padding(0, 0, 0, 24), s.Gap(12), s.Align(s.Start), s.Justify(s.Center), s.Radius(18),
						s.Background(colStrip), s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected))).OnClick(open).Children(func() {
						iconView(i, colText).Style(square(16))
						ui.Text(title).Style(s.FontSize(14))
					})
				}
				card(iconTerminal, "Terminal", a.newTerminal)
				card(iconChanges, "Changes", a.showReview)
				ui.Show(func() bool { return takesSides(c) }, func() {
					card(iconSide, "Side chat", func() { a.openSide(c, "") })
				})
			})
			ui.Show(func() bool { return takesSides(c) }, func() { a.savedSides(c) })
		})
	})
}
