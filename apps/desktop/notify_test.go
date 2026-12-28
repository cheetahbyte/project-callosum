package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

type notices struct {
	shown  []notification
	raised int
}

func (w *window) notices() *notices {
	n := &notices{}
	w.app.system.focused = func() bool { return true }
	w.app.system.raise = func() { n.raised++ }
	w.app.system.notify = func(x notification, _ func(bool)) { n.shown = append(n.shown, x) }
	return n
}

func (f *fixture) local() *client.Client {
	f.t.Helper()
	path, err := client.SocketPath(f.home, f.project)
	if err != nil {
		f.t.Fatal(err)
	}
	c := client.New(path)
	f.t.Cleanup(c.CloseIdleConnections)
	return c
}

func startElsewhere(t *testing.T, c *client.Client, workspace, conversation, prompt string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	started, err := c.Start(ctx, wire.StartRequest{RequestID: rand.Text(), Prompt: prompt, Workspace: workspace, ConversationID: conversation})
	if err != nil {
		t.Fatal(err)
	}
	return started.Run.ConversationID
}

func (w *window) polls(every time.Duration, what string, ok func() bool) {
	w.t.Helper()
	w.until(what, func() bool {
		w.Advance(every)
		return ok()
	})
}

func (w *window) quiet(n *notices, every time.Duration, want int) {
	w.t.Helper()
	for range 4 {
		w.Advance(every)
		time.Sleep(50 * time.Millisecond)
		w.Frame()
	}
	if len(n.shown) != want {
		w.t.Errorf("%d notifications, want %d: %+v", len(n.shown), want, n.shown)
	}
}

func (w *window) listsCompleted(id string) bool {
	return slices.ContainsFunc(w.app.threads.Peek(), func(t projectThread) bool { return t.key() == id && t.State == outcomeCompleted })
}

func TestUnopenedChatIsAnnouncedOnceAndOpensOnClick(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	n := w.notices()
	w.until("the first read", func() bool { return w.app.watch.folders[f.project] })
	id := startElsewhere(t, f.local(), f.project, "", "Tidy the garden")
	w.polls(assistantPoll, "the notification", func() bool { return len(n.shown) > 0 })
	if want := (notification{chatNotice + id, "Tidy the garden", "Hello ada."}); n.shown[0] != want {
		t.Errorf("announced %+v, want %+v", n.shown[0], want)
	}
	w.quiet(n, assistantPoll, 1)

	w.app.openSettings("general")
	w.app.openNotified(n.shown[0].id)
	w.shows("Hello ada.")
	if got := w.app.current.Peek().id.Peek(); got != id || w.app.settings.Peek() != "" || n.raised != 1 {
		t.Errorf("shows %q, settings %q, raised %d times", got, w.app.settings.Peek(), n.raised)
	}
	w.quiet(n, assistantPoll, 1)

	startElsewhere(t, f.local(), f.project, id, "Again")
	w.app.newChat()
	w.polls(assistantPoll, "the second notification", func() bool { return len(n.shown) > 1 })
	w.quiet(n, assistantPoll, 2)
}

func TestChatInFrontIsNotAnnouncedWhenItsRunStartedElsewhere(t *testing.T) {
	f := newFixture(t)
	id := startElsewhere(t, f.local(), f.project, "", "Look at me")
	w := f.open()
	n := w.notices()
	w.polls(assistantPoll, "the finished chat", func() bool { return w.listsCompleted(id) })
	w.app.openNotified(chatNotice + id)
	w.idle(1)
	before := w.app.threads.Peek()[0].Updated
	startElsewhere(t, f.local(), f.project, id, "Again")
	w.polls(assistantPoll, "the second run", func() bool {
		return w.listsCompleted(id) && w.app.threads.Peek()[0].Updated.After(before)
	})
	w.quiet(n, assistantPoll, 0)
}

func TestHistoryIsNotAnnouncedAfterALaunch(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.until("the first read", func() bool { return w.app.watch.folders[f.project] })
	id := startElsewhere(t, f.local(), f.project, "", "Old work")
	w.polls(assistantPoll, "the finished chat", func() bool { return w.listsCompleted(id) })

	again := f.open()
	n := again.notices()
	again.until("the finished chat", func() bool { return again.listsCompleted(id) })
	again.quiet(n, assistantPoll, 0)
}

func TestRunFollowedAndPolledIsAnnouncedOnce(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	n := w.notices()
	w.until("the first read", func() bool { return w.app.watch.folders[f.project] })
	release := f.hold()
	w.send("Take your time")
	w.until("the run", func() bool { l := w.app.current.Peek().live.Peek(); return l != nil && l.runID != "" })
	w.app.newChat()
	w.quiet(n, assistantPoll, 0)
	release()
	w.polls(assistantPoll, "the notification", func() bool { return len(n.shown) > 0 })
	w.quiet(n, assistantPoll, 1)
}

func TestUnopenedChatOfAPairedHostIsAnnounced(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	w := f.paired(b)
	n := w.notices()
	h := w.app.hosts.Peek()[0]
	w.until("the first read", func() bool { return h.watch.folders[b.back.home] })
	id := startElsewhere(t, b.local, b.back.home, "", "Water the plants")
	w.polls(hostPoll, "the notification", func() bool { return len(n.shown) > 0 })
	key := chatKey(h.address, id)
	if want := (notification{chatNotice + key, "Water the plants", "Hello ada."}); n.shown[0] != want {
		t.Errorf("announced %+v, want %+v", n.shown[0], want)
	}
	w.app.connect(h)
	w.quiet(n, hostPoll, 1)
	w.app.openNotified(n.shown[0].id)
	w.shows("Hello ada.")
	if c := w.app.current.Peek(); c.host != h.address || c.id.Peek() != id {
		t.Errorf("shows %q on %q", c.id.Peek(), c.host)
	}
}

func TestClickThatLaunchedTheAppOpensItsChat(t *testing.T) {
	f := newFixture(t)
	id := startElsewhere(t, f.local(), f.project, "", "Before the launch")
	w := f.open(func(a *app) { a.openNotified(chatNotice + id) })
	w.shows("Before the launch")
	w.polls(assistantPoll, "the clicked chat", func() bool { return w.app.current.Peek().id.Peek() == id })
	w.app.newChat()
	w.Advance(3 * assistantPoll)
	if w.app.current.Peek() != w.app.blank {
		t.Error("the click took the user back")
	}
}

func TestNotificationTogglesAreSeparateAndPersist(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	n := w.notices()
	w.settings("General")
	w.click("Notify about assistant messages")
	w.snapshot("settings-notifications")
	w.click("Back to app")
	w.shows("callo")
	w.click("callo")
	w.app.system.focused = func() bool { return false }
	w.send("Good morning")
	w.idle(1)
	w.quiet(n, assistantPoll, 0)

	again := f.open()
	if p := again.app.prefs; !p.notify.Peek() || p.notifyAssistants.Peek() {
		t.Fatalf("coding %v, assistants %v", p.notify.Peek(), p.notifyAssistants.Peek())
	}
	n = again.notices()
	again.settings("General")
	again.click("Notify when work finishes")
	again.click("Notify about assistant messages")
	again.click("Back to app")
	again.until("the first read", func() bool { return again.app.watch.folders[f.project] })
	id := startElsewhere(t, f.local(), f.project, "", "Quiet work")
	again.polls(assistantPoll, "the finished chat", func() bool { return again.listsCompleted(id) })
	again.quiet(n, assistantPoll, 0)
	again.shows("callo")
	again.click("callo")
	again.app.system.focused = func() bool { return false }
	again.send("And now?")
	again.until("the assistant's notification", func() bool { return len(n.shown) > 0 })
	again.quiet(n, assistantPoll, 1)
}

func TestEarlierSilentSettingSilencesAssistantsToo(t *testing.T) {
	var cfg config
	if err := json.Unmarshal([]byte(`{"silent":true}`), &cfg); err != nil {
		t.Fatal(err)
	}
	if p := newPreferences(&cfg); p.notify.Peek() || p.notifyAssistants.Peek() {
		t.Error("a silenced app speaks up after the update")
	}
}

func TestBlockedNotificationsAreExplainedUntilAllowed(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	denied := true
	w.app.system.focused = func() bool { return false }
	w.app.system.notify = func(_ notification, blocked func(bool)) { blocked(denied) }
	var opened string
	w.app.system.openURL = func(url string) { opened = url }
	w.send("Hello")
	w.until("the refusal", w.app.notifyBlocked.Peek)
	w.settings("General")
	w.shows("Blocked by macOS")
	w.snapshot("settings-notifications-blocked")
	w.click("Open System Settings")
	if opened != notificationSettings {
		t.Errorf("opened %q", opened)
	}
	denied = false
	w.click("Back to app")
	w.send("Hello again")
	w.until("the permission", func() bool { return !w.app.notifyBlocked.Peek() })
}

func TestNotificationPermissionRefreshesWithoutSending(t *testing.T) {
	w := newFixture(t).open()
	n := w.notices()
	denied := true
	w.app.system.notificationStatus = func(receive func(bool)) { receive(denied) }
	w.settings("General")
	w.shows("Blocked by macOS")
	denied = false
	w.app.focused()
	w.until("permission changed in System Settings", func() bool { return !w.HasText("Blocked by macOS") })
	if len(n.shown) != 0 {
		t.Fatal("reading permission delivered a notification")
	}
}
