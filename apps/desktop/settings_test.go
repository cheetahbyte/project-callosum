package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/inference/somatest"
)

func (w *window) settings(page string) {
	w.t.Helper()
	w.click("Settings")
	w.shows("Back to app")
	w.click(page)
}

func TestSettingsApplyAndSurviveARelaunch(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.settings("General")
	if !w.app.prefs.notify.Peek() {
		t.Fatal("notifications start off")
	}
	w.click("Notify when work finishes")
	w.click("Prevent sleep while running")
	w.snapshot("settings-general")
	w.click("Appearance")
	w.snapshot("settings-appearance")
	w.click("Light")
	w.click("Glass sidebar")
	w.snapshot("settings-light")
	w.click("Back to app")
	w.shows("What should we build")
	w.snapshot("new-chat-light")

	again := f.open()
	if again.app.prefs.mode.Peek() != modeLight || again.app.ui.Theme().Dark {
		t.Error("the light mode is gone")
	}
	again.settings("General")
	if p := again.app.prefs; p.notify.Peek() || !p.awake.Peek() {
		t.Errorf("notify %v, keep awake %v", p.notify.Peek(), p.awake.Peek())
	}
	if again.app.prefs.glass.Peek() {
		t.Error("the glass is back")
	}
}

func TestSettingsSearchFindsAPageByWhatIsOnIt(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.click("Settings")
	w.click("Search settings")
	w.Type("dark")
	w.shows("Appearance")
	if w.HasExactText("Keyboard shortcuts") {
		t.Error("the search shows a page that does not match")
	}
	w.Type("zzz")
	w.shows("No settings found")
}

func TestPairingAndRemovingAHostInSettings(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	w := f.open()
	w.settings("Hosts")
	w.shows("No paired hosts")
	w.click("Host name")
	w.Type("MiniPC")
	w.click("Invitation")
	w.Type(b.invite(t))
	w.Key(0, ui.KeyEnter)
	w.shows("Connected. Assistants: mini")
	w.snapshot("settings-hosts")
	if _, err := f.keys.Get(b.addr); err != nil {
		t.Fatalf("the credential was not kept: %v", err)
	}
	w.click("Remove")
	w.click("Remove from this Mac")
	w.shows("No paired hosts")
	if _, err := f.keys.Get(b.addr); err == nil {
		t.Error("the credential is still there")
	}
	w.click("Back to app")
	if w.HasText("mini") {
		t.Error("the removed host's assistant is still listed")
	}
	if again := f.open(); len(again.app.hosts.Peek()) != 0 {
		t.Error("the removed host is back after a relaunch")
	}
}

func TestUsedInvitationIsRefusedWithAReason(t *testing.T) {
	f := newFixture(t)
	b := f.box()
	w := f.open()
	var first, second error
	done := 0
	invitation := b.invite(t)
	w.app.pair(invitation, "", func(err error) { first, done = err, done+1 })
	w.until("the pairing", func() bool { return done == 1 })
	w.app.pair(invitation, "", func(err error) { second, done = err, done+1 })
	w.until("the refusal", func() bool { return done == 2 })
	if first != nil || second == nil {
		t.Errorf("first %v, second %v", first, second)
	}
}

func TestSigningInToSomaFromSettings(t *testing.T) {
	f := newFixture(t)
	f.back.environment = func(string) string { return "" }
	f.soma.Prefer("ada", somatest.Preferences{Upstream: "ada-upstream", Model: "ada-model"})
	w := f.open()
	var opened []string
	w.app.system.openURL = func(url string) { opened = append(opened, url) }
	w.settings("Account")
	w.shows("Not connected")
	w.app.somaServer.Set(f.soma.URL)
	w.click("Connect")
	w.shows("Approve this Mac")
	code := w.app.soma.Peek().SignIn.UserCode
	if len(opened) != 1 || !strings.HasPrefix(opened[0], f.soma.URL) || !w.HasText(code) {
		t.Fatalf("opened %q for the code %q", opened, code)
	}
	w.snapshot("settings-account")
	f.soma.Approve(code, "ada")
	w.shows("Connected as ada")
	w.click("Disconnect")
	w.click("Disconnect this Mac")
	w.shows("Not connected")
	if n := f.soma.Live(); n > 1 {
		t.Errorf("%d tokens are still valid", n)
	}
}

func TestReplyIsAnnouncedOnceAndOnlyWhenNotWatched(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	var told []string
	watching := false
	w.app.system.focused = func() bool { return watching }
	w.app.system.notify = func(n notification, _ func(bool)) { told = append(told, n.title+": "+n.body) }
	w.shows("callo")
	w.click("callo")
	w.send("Good morning")
	w.until("the notification", func() bool { return len(told) > 0 })
	w.Advance(3 * assistantPoll)
	if !slices.Equal(told, []string{"callo: Hello ada."}) {
		t.Errorf("announced %q", told)
	}
	watching = true
	w.send("And again")
	w.until("the second reply", func() bool {
		return len(w.app.current.Peek().turns.Peek()) == 2 && w.app.current.Peek().live.Peek() == nil
	})
	w.Advance(3 * assistantPoll)
	if len(told) != 1 {
		t.Errorf("a reply the user watched was announced: %q", told)
	}
}

func TestMacStaysAwakeOnlyWhileWorkIsFollowed(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	held := 0
	w.app.system.keepAwake = func() func() { held++; return func() { held-- } }
	w.app.prefs.awake.Set(true)
	w.send("Work")
	w.until("the Mac kept awake", func() bool { return held == 1 })
	release()
	w.until("the end of the run", func() bool { return !w.app.anyLive() })
	w.until("the Mac free to sleep", func() bool { w.Advance(1e9); return held == 0 })
}

func TestSettingsOfferUpdatesOnlyWhereTheyWork(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.Resize(1320, 1300)
	w.settings("General")
	w.shows("Local build")
	if w.HasText("Check for updates") {
		t.Error("a copy that cannot update itself offers to")
	}

	released := f.open()
	checks, automatic := 0, true
	released.app.system.version = "1.2.0"
	released.app.system.updates = &updates{check: func() { checks++ }, automatic: func() bool { return automatic }, setAutomatic: func(on bool) { automatic = on }}
	released.Resize(1320, 1300)
	released.settings("General")
	released.shows("Version 1.2.0")
	released.click("Check for updates")
	released.click("Check automatically")
	released.snapshot("settings-updates")
	if checks != 1 || automatic {
		t.Errorf("checked %d times, automatic checks %v", checks, automatic)
	}
}
