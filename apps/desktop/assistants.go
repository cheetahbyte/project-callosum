package main

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const assistantPoll = 10 * time.Second

// assistant is one of this Mac, or of the paired host at Host.
type assistant struct {
	runtime.AssistantItem
	Host string
}

func (x assistant) key() string {
	if x.Host == "" {
		return x.ID
	}
	return x.Host + "/" + x.ID
}

func newAssistants() *ui.Signal[[]assistant] {
	return ui.NewSignalFunc[[]assistant](nil, func(x, y []assistant) bool { return reflect.DeepEqual(x, y) })
}

// assistantChat returns the main chat of an assistant and takes over its current
// name and look. It writes signals, so views read helpers instead.
func (a *app) assistantChat(item assistant) *chat {
	c := a.helpers[item.key()]
	if c == nil {
		c = newChat()
		c.assistant, c.host, c.key = item.ID, item.Host, item.key()
		c.choice = ui.NewSignal(a.cfg.AssistantModels[c.key])
		a.helpers[c.key] = c
	}
	c.setAvatar(item.Avatar)
	c.title.Set(item.Name)
	return c
}

func (a *app) openAssistant(item assistant) {
	c := a.helpers[item.key()]
	if c == nil {
		return
	}
	if a.current.Peek() != c {
		a.markNew(c)
	}
	a.show(c)
	a.noteReplies(c)
	if c.live.Peek() == nil {
		a.load(c)
	}
}

type assistantRead struct {
	poll
	again bool
}

func (r *assistantRead) start(urgent bool) bool {
	if r.reading {
		r.again = r.again || urgent
		return false
	}
	r.reading, r.again = true, false
	return true
}

// A read already in flight may predate a completed turn or Apply.
func (r *assistantRead) superseded() bool {
	if !r.again {
		return false
	}
	r.reading = false
	return true
}

func (a *app) refreshChatAvatar(c *chat) {
	if c.assistant == "" || a.helpers[c.key] != c {
		return
	}
	if c.host == "" {
		a.refreshAssistants(true)
	} else if h := a.host(c.host); h != nil {
		a.refreshHost(h, true)
	}
}

// Older hosts keep streaming a completed reply while its project runs.
func (a *app) checkAssistantHandoff(c *chat, t *turn) {
	if t.runID == "" || c.checkingWork || t.done.Peek() {
		return
	}
	c.checkingWork = true
	l := a.link(c)
	go func() {
		view, err := a.read(l)
		a.ui.Post(func() {
			c.checkingWork = false
			if err != nil || c.live.Peek() != t || t.done.Peek() || view.ID != c.id.Peek() {
				return
			}
			for _, item := range view.Turns {
				if item.RunID != t.runID || item.Outcome != outcomeCompleted || len(item.ProjectWork) == 0 {
					continue
				}
				t.restoreReply(item)
				a.endFollowing(c, t, true, false)
				return
			}
		})
	}()
}

// A worktree may still be provisioning when the parent's reply is saved.
func (a *app) awaitProjectLinks(c *chat, t *turn, item runtime.TurnItem) {
	if item.Outcome != outcomeCompleted || t.handoffChecks >= 3 {
		return
	}
	expected := 0
	for _, step := range item.ActivitySummary {
		if step.Tool == "start_work" || step.Tool == "continue_work" {
			expected += step.Count - step.Failed - step.Unknown
		}
	}
	if expected <= len(item.ProjectWork) {
		return
	}
	version := c.version
	delay := 250 * time.Millisecond << t.handoffChecks
	t.handoffChecks++
	a.ui.After(delay, func() {
		if a.ctx.Err() == nil && c.version == version && c.live.Peek() == nil && !c.loading.Peek() && len(t.work.Peek()) < expected {
			a.load(c)
		}
	})
}

// pollAssistants also finds replies that no message from this app asked for,
// such as reports about finished project work.
func (a *app) pollAssistants() {
	a.refreshAssistants(false)
	a.ui.After(assistantPoll, func() {
		a.refreshSite(nil)
		a.pollAssistants()
	})
}

func (a *app) refreshAssistants(urgent bool) {
	if !a.assistantsPoll.start(urgent) {
		return
	}
	go func() {
		items, err := a.back.assistants(a.ctx)
		if a.ctx.Err() != nil {
			return
		}
		a.ui.Post(func() {
			if a.assistantsPoll.superseded() {
				a.refreshAssistants(false)
				return
			}
			if a.assistantsPoll.done(err) {
				a.notice.Set("Could not read your assistants: " + err.Error())
			}
			if err == nil {
				a.takeAssistants("", items)
			}
		})
	}()
}

// takeAssistants replaces the listed assistants of one host, "" for this Mac,
// and looks for new replies in their chats.
func (a *app) takeAssistants(host string, items []runtime.AssistantItem) {
	byHost := map[string][]assistant{}
	for _, x := range a.assistants.Peek() {
		if x.Host != host {
			byHost[x.Host] = append(byHost[x.Host], x)
		}
	}
	for _, item := range items {
		x := assistant{AssistantItem: item, Host: host}
		c := a.assistantChat(x)
		if t := c.live.Peek(); t != nil {
			a.checkAssistantHandoff(c, t)
		} else if !c.loading.Peek() {
			a.load(c)
		}
		byHost[host] = append(byHost[host], x)
	}
	next := byHost[""]
	for _, h := range a.hosts.Peek() {
		next = append(next, byHost[h.address]...)
	}
	a.assistants.Set(next)
	a.openClicked()
	if a.menu.open && a.menu.chat == nil {
		a.menuOpened()
	}
	a.refreshTray()
}

func settled(t *turn) bool {
	return t.done.Peek() && settledOutcome(t.outcome.Peek())
}

func settledOutcome(outcome string) bool {
	return !slices.Contains([]string{outcomeUnfinished, outcomeLost, "cancelled", "stopped"}, outcome)
}

// noteReplies counts the replies after the last one seen in an assistant's
// chat. What was there before the app first saw the chat is not news.
func (a *app) noteReplies(c *chat) {
	if c.assistant == "" {
		return
	}
	defer a.refreshTray()
	turns := slices.DeleteFunc(slices.Clone(c.turns.Peek()), func(t *turn) bool { return !settled(t) })
	last := ""
	if len(turns) > 0 {
		last = turns[len(turns)-1].runID
	}
	seen, known := a.cfg.Seen[c.key]
	at := slices.IndexFunc(turns, func(t *turn) bool { return t.runID == seen })
	if c.counted && known && (seen == "" || at >= 0) {
		for _, t := range turns[at+1:] {
			a.announce(c, t)
		}
	}
	if !c.counted {
		for _, t := range turns {
			a.announced[t.runID] = true
		}
	}
	c.counted = true
	if known && !a.viewing(c) && (seen == "" || at >= 0) {
		c.unread.Set(len(turns) - at - 1)
		return
	}
	c.unread.Set(0)
	if !known || seen != last {
		a.cfg.Seen[c.key] = last
		a.save()
	}
}

// markNew remembers where the unread replies begin, for the time the chat is
// open.
func (a *app) markNew(c *chat) {
	c.newFrom.Set(0)
	turns := slices.DeleteFunc(slices.Clone(c.turns.Peek()), func(t *turn) bool { return !settled(t) })
	if n := c.unread.Peek(); n > 0 && n <= len(turns) {
		c.newFrom.Set(turns[len(turns)-n].id)
	}
}

func (a *app) assistantRow(item assistant) {
	c := a.helpers[item.key()]
	h := a.host(item.Host)
	ui.Row().Label(func() string {
		if h == nil {
			return item.Name
		}
		return item.Name + " on " + h.title()
	}).Style(styleRow, s.When(func() bool { return a.current.Get() == c }, styleRowSelected)).
		ContextMenu(func(m *ui.Menu) { m.Item("Configure…").OnClick(func() { a.configureAssistant(item) }) }).
		OnClick(func() { a.openAssistant(item) }).Children(func() {
		ui.DynamicOn(c.look.Get, func(look runtime.AvatarItem) { ui.Icon(avatarIcon(look)).Style(square(16)) })
		ui.Text(item.Name).Style(styleRowText)
		if h != nil {
			ui.Text(func() string {
				if h.state.Get() == hostOffline {
					return "Offline"
				}
				return h.title()
			}).Tooltip(h.address).Style(s.FontSize(12), s.TextColor(colFaint), s.SingleLine(true), s.MaxWidth(90))
		}
		asks := ui.NewMemo(func() bool { return len(a.questionsOf(c)) > 0 })
		ui.Show(asks, func() {
			ui.Box().Label("Waiting for your answer").Tooltip("Waiting for your answer").Style(square(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Background(colOrange), s.TextColor(s.Hex("#FFFFFF"))).Children(func() {
				ui.Text("?").Style(s.FontSize(11), s.FontWeight(s.Bold))
			})
		})
		ui.Show(func() bool { return c.live.Get() != nil && !asks.Get() }, func() { ui.Spinner().Style(square(13)) })
		ui.Show(func() bool { return c.unread.Get() > 0 }, func() {
			ui.Box().Label(func() string { return fmt.Sprintf("%d unread", c.unread.Get()) }).Style(s.Height(18), s.MinWidth(18), s.Padding(0, 5),
				s.Radius(9), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Background(colBadge), s.TextColor(colLink)).Children(func() {
				ui.Text(func() string {
					if n := c.unread.Get(); n < 100 {
						return strconv.Itoa(n)
					}
					return "99+"
				}).Style(s.FontSize(11), s.FontWeight(s.Medium))
			})
		})
	})
}

func (a *app) workRow(c *chat, w runtime.ProjectWorkItem) {
	state := map[string]string{"completed": "Done", "running": "Working", "failed": "Failed", "cancelled": "Stopped", "not_started": "Not started"}[w.Outcome]
	ui.Row().Label("Open work in "+w.ProjectName).Style(s.Width(s.Fill), s.Height(40), s.Padding(0, 14), s.Gap(9), s.Align(s.Center), s.Radius(12),
		s.Background(colStrip), s.Cursor(s.CursorPointer), s.Hover(s.Background(colSelected))).OnClick(func() {
		a.raise()
		if c.host != "" {
			a.openHostedWork(c, w)
			return
		}
		a.openWork(w)
	}).Children(func() {
		iconView(iconFolder, colText).Style(square(16), s.TextColor(colMuted))
		ui.Text(w.ProjectName).Style(styleRowText)
		ui.Text(cmp.Or(state, "Outcome unknown")).Style(s.FontSize(13), s.TextColor(colMuted))
		iconView(iconForward, colMuted).Style(square(14), s.TextColor(colMuted))
	})
}

func (a *app) openWork(w runtime.ProjectWorkItem) {
	threads := a.threads.Peek()
	if i := slices.IndexFunc(threads, func(t projectThread) bool { return t.ID == w.ConversationID }); i >= 0 {
		a.open(threads[i])
		return
	}
	a.open(projectThread{ThreadItem: runtime.ThreadItem{ID: w.ConversationID, Workspace: w.Workspace, Title: w.ProjectName}, Project: w.Workspace})
}
