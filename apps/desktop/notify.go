package main

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	chatNotice      = "chat/"
	assistantNotice = "assistant/"

	notificationSettings = "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=com.cheetahbyte.callosum.desktop"
)

type notification struct{ id, title, body string }

type threadMark struct {
	state   string
	updated time.Time
}

// threadWatch finds runs that ended between two reads of a chat list. The first
// read of a folder only says what was already there.
type threadWatch struct {
	folders map[string]bool
	marks   map[string]threadMark
}

func (w *threadWatch) take(folders []string, threads []projectThread, folder func(projectThread) string) []projectThread {
	if w.marks == nil {
		w.folders, w.marks = map[string]bool{}, map[string]threadMark{}
	}
	var ended []projectThread
	for _, t := range threads {
		last, known := w.marks[t.ID]
		now := markOf(t)
		switch {
		case known && last.state == now.state && last.updated.Equal(now.updated):
		case (known || w.folders[folder(t)]) && settledOutcome(t.State):
			ended = append(ended, t)
		default:
			w.marks[t.ID] = now
		}
	}
	for _, f := range folders {
		w.folders[f] = true
	}
	return ended
}

func (w *threadWatch) told(t projectThread) { w.marks[t.ID] = markOf(t) }

func markOf(t projectThread) threadMark { return threadMark{t.State, t.Updated} }

func (a *app) pollThreads() {
	if !a.readingThreads {
		a.refreshThreads(false)
	}
	a.ui.After(assistantPoll, a.pollThreads)
}

func (a *app) refreshThreads(report bool) {
	a.refreshN++
	a.readingThreads = true
	n, projects := a.refreshN, slices.Clone(a.projects.Peek())
	go func() {
		threads, read, err := a.back.threads(a.ctx, projects)
		a.ui.Post(func() {
			if n != a.refreshN {
				return
			}
			a.readingThreads = false
			a.localThreads = threads
			a.showThreads()
			a.noteEnded(&a.watch, a.watch.take(read, threads, func(t projectThread) string { return t.Project }))
			if err != nil && report {
				a.notice.Set(err.Error())
			}
		})
	}()
}

// noteEnded announces the last run of each chat. A chat that cannot be read
// stays unmarked, so that the next read of the list tries again.
func (a *app) noteEnded(w *threadWatch, ended []projectThread) {
	for _, t := range ended {
		if !a.prefs.notify.Peek() || a.system.notify == nil {
			w.told(t)
			continue
		}
		c := a.chats[t.key()]
		if c == nil {
			c = chatOf(t)
		}
		l := a.link(c)
		go func() {
			view, err := a.read(l)
			if err != nil {
				return
			}
			a.ui.Post(func() {
				if h := a.host(t.Host); t.Host != "" && (h == nil || &h.watch != w) {
					return
				}
				w.told(t)
				if shown := a.chats[t.key()]; shown != nil {
					c = shown
				}
				a.announceLast(c, view.Turns)
			})
		}()
	}
}

func (a *app) announceLast(c *chat, turns []runtime.TurnItem) {
	if len(turns) > 0 {
		a.announce(c, savedTurn(0, turns[len(turns)-1]))
	}
}

// announce tells about a reply once, unless the user is looking at it.
func (a *app) announce(c *chat, t *turn) {
	if t.runID == "" || a.announced[t.runID] || !settled(t) {
		return
	}
	a.announced[t.runID] = true
	id, wanted := chatNotice+chatKey(c.host, c.id.Peek()), a.prefs.notify
	if c.assistant != "" {
		id, wanted = assistantNotice+c.key, a.prefs.notifyAssistants
	}
	if a.viewing(c) || a.system.notify == nil || !wanted.Peek() {
		return
	}
	_, answer := split(t.text.Peek(), t.ends.Peek())
	body := firstLine(strings.Trim(strings.TrimSpace(answer), "#*_ "))
	if t.outcome.Peek() != outcomeCompleted {
		body = "The work did not finish. Open the chat for details."
	}
	a.system.notify(notification{id, c.title.Peek(), shorten(body, 160)}, func(denied bool) {
		a.notifyBlocked.Set(denied)
		if !denied && a.settings.Peek() == "general" {
			a.refreshNotificationStatus()
		}
	})
}

func (a *app) refreshNotificationStatus() {
	if a.system.notificationStatus == nil {
		return
	}
	a.system.notificationStatus(func(denied bool) {
		a.ui.Post(func() { a.notifyBlocked.Set(denied) })
	})
}

// openNotified opens the chat of a clicked notification. After a launch by that
// click it waits for the chat to be listed, unless the user goes elsewhere.
func (a *app) openNotified(id string) {
	a.clicked = id
	if a.ui != nil {
		a.openClicked()
	}
}

func (a *app) openClicked() {
	if key, ok := strings.CutPrefix(a.clicked, assistantNotice); ok {
		if i := slices.IndexFunc(a.assistants.Peek(), func(x assistant) bool { return x.key() == key }); i >= 0 {
			a.settings.Set("")
			a.openAssistant(a.assistants.Peek()[i])
			a.raise()
		}
		return
	}
	key, ok := strings.CutPrefix(a.clicked, chatNotice)
	if !ok {
		return
	}
	if i := slices.IndexFunc(a.threads.Peek(), func(t projectThread) bool { return t.key() == key }); i >= 0 {
		a.settings.Set("")
		a.open(a.threads.Peek()[i])
		a.raise()
	} else if c := a.chats[key]; c != nil {
		a.reopen(c)
		a.raise()
	}
}

func (a *app) notificationRows() {
	settingGroup("Notifications", func() {
		settingRow("Notify when work finishes", "Show a notification when a run ends in a coding chat you are not looking at", func() { a.toggle("Notify when work finishes", a.prefs.notify, a.savePreferences) })
		settingRow("Notify about assistant messages", "Show a notification when an assistant writes in a chat you are not looking at", func() {
			a.toggle("Notify about assistant messages", a.prefs.notifyAssistants, a.savePreferences)
		})
		ui.Show(a.notifyBlocked, func() {
			settingRow("Blocked by macOS", "macOS does not let Callosum show notifications. Allow them in System Settings.", func() {
				if a.system.openURL != nil {
					settingButton("Open System Settings", func() { a.system.openURL(notificationSettings) })
				}
			})
		})
	})
}
