package main

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// sideChat ties a chat in a tab to the one it is about. It knows that chat's
// work as it was at the first question, and cannot change it.
type sideChat struct {
	parent   *chat
	composer ui.Element
	list     *ui.ListElement[*turn, int]
	focus    bool // the composer takes the focus once it is shown
}

// sideAsk is a question on its way from a main chat to a side chat of its own.
type sideAsk struct {
	sending     bool
	unconfirmed *wire.StartRequest
}

const sideNeedsWork = "A side chat can start while the main chat is working."

func newSide(parent *chat) *chat {
	c := newChat()
	attachSide(c, parent)
	return c
}

func attachSide(c, parent *chat) {
	c.side = &sideChat{parent: parent}
	c.workspace, c.place = parent.workspace, parent.place
}

// openSide asks question about the live work of c in a new side chat. The
// draft of c stays until the runtime accepts the question. Without a question
// it shows an empty side chat.
func (a *app) openSide(c *chat, question string) {
	if question == "" {
		a.showSide(c, a.emptySide(c))
		return
	}
	if c.asking.sending {
		return
	}
	req, ok := sideOpening(c, c.asking.unconfirmed, question)
	if !ok {
		c.problem.Set(sideNeedsWork)
		return
	}
	draft, l := c.draft.Peek(), a.link(c)
	c.asking.sending = true
	c.problem.Set("")
	go func() {
		host, owner, err := a.ready(l)
		if err != nil {
			a.ui.Post(func() {
				c.asking.sending = false
				c.problem.Set("Nothing was sent. " + err.Error())
			})
			return
		}
		req.Workspace = owner
		started, err := a.send(host, l, req)
		if err != nil {
			host.CloseIdleConnections()
			a.ui.Post(func() {
				c.asking = sideAsk{}
				if refused(err) {
					c.problem.Set("Not sent. " + err.Error())
					return
				}
				c.asking.unconfirmed = &req
				c.problem.Set("The runtime did not confirm this question, so it may be running. Sending it again unchanged will not run it twice.")
			})
			return
		}
		a.ui.Post(func() {
			c.asking = sideAsk{}
			if c.draft.Peek() == draft {
				c.draft.Set("")
			}
			side := newSide(c)
			side.id.Set(started.Run.ConversationID)
			if started.Run.Workspace != "" {
				side.workspace = started.Run.Workspace
			}
			side.title.Set(firstLine(question))
			a.chats[started.Run.ConversationID] = side
			t := a.addSideTurn(side, question)
			t.runID = started.Run.RunID
			a.showSide(c, side)
			a.refresh()
			go a.follow(side, t, t.runID, host)
		})
	}()
}

// sideOpening is the request that opens a side chat of parent, or a repeat of
// last if that asked the same and its acceptance is unknown.
func sideOpening(parent *chat, last *wire.StartRequest, question string) (wire.StartRequest, bool) {
	if last != nil && last.Prompt == question {
		return *last, true
	}
	t := parent.live.Peek()
	if t == nil || t.runID == "" {
		return wire.StartRequest{}, false
	}
	return wire.StartRequest{RequestID: rand.Text(), Prompt: question, ConversationID: parent.id.Peek(), FollowUpDuring: t.runID, NextTurn: new(bool)}, true
}

// submitSide sends the draft of a side chat. The model is always the one of
// the chat it is about.
func (a *app) submitSide(c *chat) {
	draft := c.draft.Peek()
	text := strings.TrimSpace(draft)
	if text == "" {
		return
	}
	if _, _, command := parseSkillSubmission(draft); command || len(c.files.Peek()) > 0 {
		c.problem.Set("A side chat takes no skills or attachments.")
		return
	}
	if t := c.live.Peek(); t != nil {
		a.steer(c, t, text)
		return
	}
	l := a.link(c)
	req := wire.StartRequest{RequestID: rand.Text(), Prompt: text, ConversationID: l.conversation}
	if l.conversation == "" {
		var ok bool
		if req, ok = sideOpening(c.side.parent, c.unconfirmed, text); !ok {
			c.problem.Set(sideNeedsWork)
			return
		}
		l = a.link(c.side.parent)
	} else if last := c.unconfirmed; last != nil && last.Prompt == text {
		req = *last
	}
	if c.title.Peek() == "" {
		c.title.Set(firstLine(text))
	}
	c.problem.Set("")
	c.draft.Set("")
	t := a.addSideTurn(c, text)
	if c.side.list != nil && c.side.list.Valid() {
		c.side.list.ScrollToEnd()
	}
	go a.start(c, t, l, req, draft)
}

func (a *app) addSideTurn(c *chat, prompt string) *turn {
	a.turnID++
	t := newTurn(a.turnID, prompt)
	t.started, t.sent = a.ui.Now(), time.Now()
	c.turns.Set(append(slices.Clone(c.turns.Peek()), t))
	a.begin(c, t)
	return t
}

func (a *app) emptySide(parent *chat) *chat {
	for _, t := range parent.tabs.Peek() {
		if t.kind == tabSide && t.side.id.Peek() == "" && len(t.side.turns.Peek()) == 0 {
			return t.side
		}
	}
	return newSide(parent)
}

// showSide shows the tab of side beside parent, with the focus in its composer.
func (a *app) showSide(parent, side *chat) {
	side.side.focus = true
	tabs := parent.tabs.Peek()
	if at := slices.IndexFunc(tabs, func(t *tab) bool { return t.side == side }); at >= 0 {
		parent.tab.Set(tabs[at])
	} else {
		a.addTab(parent, &tab{kind: tabSide, side: side})
	}
	if a.current.Peek() == parent {
		a.tabsOpen.Set(true)
	}
	a.focusSide(side)
}

func (a *app) focusSide(c *chat) {
	if c.side.composer.Valid() {
		c.side.focus = false
		c.side.composer.Focus()
	}
}

func (a *app) openSavedSide(parent *chat, x projectThread) {
	c := a.chats[x.ID]
	if c == nil {
		c = newChat()
		c.id.Set(x.ID)
		a.chats[x.ID] = c
	}
	if c.side == nil {
		attachSide(c, parent)
		c.title.Set(x.Title)
	}
	c.workspace = x.Workspace
	a.showSide(parent, c)
	if c.live.Peek() == nil {
		a.load(c)
	}
}

// sideLive reports whether a side chat is being answered.
func (a *app) sideLive() bool {
	for _, c := range a.chats {
		if c.side != nil && c.live.Peek() != nil ||
			slices.ContainsFunc(c.tabs.Peek(), func(t *tab) bool { return t.side != nil && t.side.live.Peek() != nil }) {
			return true
		}
	}
	return false
}

// sideShown reports whether c is the side chat on screen.
func (a *app) sideShown(c *chat) bool {
	t := a.current.Peek().tab.Peek()
	return c.side != nil && a.tabsOpen.Peek() && t != nil && t.side == c
}

func (b *backend) sideChats(ctx context.Context, workspace, parent string) ([]projectThread, error) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	view, err := b.runtime(workspace).ReadThreads(ctx)
	var sides []projectThread
	for _, t := range view.Threads {
		if t.SideOf == parent {
			sides = append(sides, projectThread{ThreadItem: t, Project: workspace})
		}
	}
	return sides, err
}

// takesSides reports whether side chats can be opened beside c: the saved
// project chats of this Mac.
func takesSides(c *chat) bool {
	return c.host == "" && c.assistant == "" && c.workRun == "" && c.side == nil && c.id.Get() != ""
}

// savedSides lists the side chats of c for reopening.
func (a *app) savedSides(c *chat) {
	saved, problem := ui.NewSignalFunc[[]projectThread](nil, slices.Equal), ui.NewSignal("")
	workspace, id := a.link(c).workspace, c.id.Peek()
	go func() {
		sides, err := a.back.sideChats(a.ctx, workspace, id)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			saved.Set(sides)
			if err != nil {
				problem.Set("Could not list the side chats: " + err.Error())
			}
		})
	}()
	ui.Show(func() bool { return problem.Get() != "" }, func() {
		ui.Text(problem).Selectable().Style(s.FontSize(13), s.TextColor(colRed))
	})
	ui.Show(func() bool { return len(saved.Get()) > 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Margin(12, 0, 0, 0)).Children(func() {
			ui.Text("Side chats").Style(s.FontSize(14), s.TextColor(colMuted), s.Padding(0, 0, 4, 0))
			ui.ScrollView().Style(s.Width(s.Fill), s.MaxHeight(240)).Children(func() {
				ui.For(saved, func(x projectThread) string { return x.ID }, func(x projectThread) {
					ui.Row().Label("Open side chat " + x.Title).Role(ui.RoleButton).Style(styleRow).OnClick(func() { a.openSavedSide(c, x) }).Children(func() {
						iconView(iconSide, colSecondary).Style(square(16))
						ui.Text(x.Title).Style(styleRowText)
					})
				})
			})
		})
	})
}

func (a *app) sideView(c *chat) {
	ui.Show(func() bool { return len(c.turns.Get()) > 0 }, func() {
		c.side.list = ui.List(c.turns, func(t *turn) int { return t.id }, func(t *turn, _ ui.ListRow) {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16, 20, 24, 20), s.Gap(14)).Children(func() { a.turnView(c, t) })
		}).FollowEnd()
		c.side.list.Label("Side conversation").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
	}, func() {
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(24), s.Gap(6)).Children(func() {
			ui.Show(func() bool { return c.id.Get() != "" }, func() {
				ui.Show(c.loading, func() { ui.Spinner().Label("Loading side chat").Style(square(18)) })
			}, func() {
				iconView(iconSide, colMuted).Style(square(28), s.Margin(0, 0, 8, 0))
				ui.Text("Side chat").Style(s.FontSize(15), s.FontWeight(s.Semibold))
				ui.Text("Ask a follow-up here without interrupting the main chat").Style(s.FontSize(14), s.TextColor(colMuted), s.TextAlign(s.Center))
			})
		})
	})
	a.sideComposer(c)
}

func (a *app) sideComposer(c *chat) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, 16, 16, 16), s.NoShrink(true)).Children(func() {
		problemView(c)
		ui.Show(func() bool {
			return c.id.Get() == "" && c.live.Get() == nil && c.side.parent.live.Get() == nil && c.problem.Get() == ""
		}, func() {
			ui.Text(sideNeedsWork).Style(s.FontSize(13), s.TextColor(colMuted), s.Padding(0, composerInset, 10, composerInset))
		})
		ui.Column().Style(s.Width(s.Fill), s.Radius(23), s.Background(colComposer), s.BorderWidth(1), s.BorderColor(colEdge), s.Padding(8), s.Gap(5),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 40, Color: colComposerShadow})).Children(func() {
			a.messageField(c, "Ask a follow-up", nil).Label("Side chat message").Ref(&c.side.composer).Style(s.Width(s.Fill), s.MinHeight(49), s.Padding(6, 5, 0, 5))
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() { a.sendButton(c, colText, colCanvas, nil) })
		})
	})
	if c.side.focus {
		a.focusSide(c)
	}
}
