package main

import (
	"bytes"
	"context"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// tray records what the menu bar item shows.
func (w *window) tray() *trayState {
	state := &trayState{}
	w.app.system.tray = func(next trayState) { *state = next }
	w.app.refreshTray()
	return state
}

// panel opens the menu bar panel beside the main window, which is not in front.
func (w *window) panel() *window {
	w.t.Helper()
	w.app.system.focused = func() bool { return false }
	w.app.menuOpened()
	return &window{Tester: ui.NewTester(w.app.menuPanel, menuWidth, 480), t: w.t, app: w.app}
}

// both draws the main window too, which carries the app's timers and results.
func (w *window) both(panel *window, what string, ok func() bool) {
	w.t.Helper()
	w.until(what, func() bool { panel.Frame(); return ok() })
}

func TestMenuBarPanelSharesTheAssistantsChat(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	w.shows("callo")
	state := w.tray()
	before := w.app.current.Peek()
	p := w.panel()
	p.shows("callo")
	p.Type("From the menu bar")
	p.Key(0, ui.KeyEnter)
	w.both(p, "the reply in the panel", func() bool { return p.HasText("Hello ada.") && w.app.menu.chat.live.Peek() == nil })
	p.snapshot("menu-bar")
	if w.app.current.Peek() != before {
		t.Error("the panel changed what the main window shows")
	}
	if !state.open || state.name != "callo" || state.unread != 0 {
		t.Errorf("the item shows %+v", *state)
	}
	w.click("callo")
	w.shows("From the menu bar")
}

func TestMenuBarCountsRepliesUntilThePanelShowsThem(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	f.assistant()
	w := f.open()
	w.shows("callo")
	state := w.tray()
	w.click("callo")
	w.send("Take a while")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})
	w.app.system.focused = func() bool { return false }
	release()
	w.until("the badge", func() bool { return state.unread == 1 })
	w.app.menuOpened()
	if state.unread != 0 {
		t.Errorf("%d unread while the panel shows the chat", state.unread)
	}
	w.app.menuClosed()
	if state.open || state.unread != 0 {
		t.Errorf("after closing the item shows %+v", *state)
	}
}

func TestMenuBarBadgeClearsWhenTheMainWindowComesToTheFront(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	w.shows("callo")
	state := w.tray()
	front := true
	w.app.system.focused = func() bool { return front }
	w.click("callo")
	w.send("Good morning")
	front = false
	w.until("the badge", func() bool { return state.unread == 1 })
	front = true
	w.app.focused()
	if state.unread != 0 {
		t.Errorf("%d unread in front of the user", state.unread)
	}
}

func TestMenuBarStopsTheReplyItShows(t *testing.T) {
	f := newFixture(t)
	f.hold()
	f.assistant()
	w := f.open()
	w.shows("callo")
	w.tray()
	p := w.panel()
	p.Frame()
	p.Type("Take your time")
	p.Key(0, ui.KeyEnter)
	w.both(p, "accepted run", func() bool {
		live := w.app.menu.chat.live.Peek()
		return live != nil && live.runID != ""
	})
	p.click("Stop")
	w.both(p, "the end of the run", func() bool { return p.HasText("Stopped after") })
}

func TestMenuBarNeverReplacesAMissingHostedAssistant(t *testing.T) {
	f := newFixture(t)
	f.assistant()
	w := f.open()
	w.shows("callo")
	state := w.tray()
	w.app.menu.assistant.Set("mini:8443/gone")
	w.app.refreshTray()
	if state.name != "" {
		t.Errorf("the item stands for %q", state.name)
	}
	p := w.panel()
	p.shows("host is not available")
	w.app.menu.assistant.Set("gone")
	w.app.refreshTray()
	if state.name != "callo" {
		t.Errorf("a missing assistant of this Mac was replaced by %q", state.name)
	}
}

func TestMenuBarSettingsApplyAndSurviveARelaunch(t *testing.T) {
	f := newFixture(t)
	first := f.assistant()
	second, err := f.back.runtime(f.back.home).CreateAssistant(t.Context(), "nova")
	if err != nil {
		t.Fatal(err)
	}
	w := f.open()
	w.shows("nova")
	state := w.tray()
	w.Resize(1320, 1200)
	w.settings("General")
	w.click("Menu bar assistant")
	w.Frame()
	other, id := "nova", second.ID
	if state.name == "nova" {
		other, id = "callo", first
	}
	w.click(other)
	w.Advance(time.Second)
	w.Frame()
	w.click("Start without opening the window")
	w.snapshot("settings-menu-bar")
	if state.name != other {
		t.Errorf("the item stands for %q, want %q", state.name, other)
	}
	again := f.open()
	if !again.app.startsHidden() || again.app.menu.assistant.Peek() != id {
		t.Errorf("after a relaunch: hidden %v, assistant %q", again.app.startsHidden(), again.app.menu.assistant.Peek())
	}
	again.tray()
	again.Resize(1320, 1200)
	again.settings("General")
	again.click("Show in menu bar")
	if again.app.startsHidden() || f.open().app.menu.shown.Peek() {
		t.Error("the app would start without a window or a menu bar item")
	}
}

func TestTrayPictureIsATemplateUntilItHasABadge(t *testing.T) {
	for name, state := range map[string]trayState{"plain": {}, "open": {open: true, chevron: 1}, "unread": {unread: 3}, "many": {unread: 12}, "shape": {look: runtime.AvatarItem{Shape: "chat"}}} {
		data, template, width, err := trayPicture(state, true)
		if err != nil {
			t.Fatal(err)
		}
		if template != (state.unread == 0) {
			t.Errorf("%s: template %v", name, template)
		}
		picture, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if got := picture.Bounds().Dx(); got != width*trayScale {
			t.Errorf("%s: %d pixels for %d points", name, got, width)
		}
		inked, blue, body := 0, 0, 0
		for y := range picture.Bounds().Dy() {
			for x := range picture.Bounds().Dx() {
				c, _ := color.NRGBAModel.Convert(picture.At(x, y)).(color.NRGBA)
				if c.A > 128 {
					inked++
				}
				if c.A > 128 && c.B > 200 && c.R < 100 {
					blue++
				}
				if c.A > 128 && y > picture.Bounds().Dy()*3/4 {
					body++
				}
			}
		}
		if inked == 0 || (blue > 0) != (state.unread > 0) {
			t.Errorf("%s: %d inked and %d blue pixels", name, inked, blue)
		}
		if !state.open && body == 0 {
			t.Errorf("%s: the assistant is missing", name)
		}
		if dir := os.Getenv("CALLOSUM_DESKTOP_SNAPSHOTS"); dir != "" {
			if err = os.WriteFile(filepath.Join(dir, "tray-"+name+".png"), data, 0o600); err != nil { //nolint:gosec // The developer names the directory.
				t.Fatal(err)
			}
		}
	}
}

func TestSavedMenuBarChoiceIsNotTakenFromTheOldApp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desktop.json")
	saved := &config{path: path, Hosts: []hostConfig{}, AssistantModels: map[string]modelChoice{}, Seen: map[string]string{}, MenuBar: &menuBarConfig{Hidden: true, Assistant: "mini:8443/a"}}
	if err := saved.save(); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(context.Background(), nil, cfg)
	if a.menu.shown.Peek() || a.menu.assistant.Peek() != "mini:8443/a" {
		t.Errorf("loaded %+v", *cfg.MenuBar)
	}
}
