package main

import (
	"os"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

// system is what the app asks of the desktop. Its functions are nil where
// there is none, as in tests.
type system struct {
	newSwitch    func(label string, on bool, changed func(bool)) (platformSwitch, error)
	setTheme     func(mode string)
	notify       func(title, body string, clicked func())
	focused      func() bool
	keepAwake    func() (release func())
	openAtLogin  func() bool
	setLoginItem func(bool) error
	openURL      func(string)
	reveal       func(path string)
	preview      func(name string, data []byte) error             // never opens the file with an app
	save         func(name string, data []byte, done func(error)) // asks where first
	raise        func()                                           // brings the main window forward
	tray         func(trayState)
	version      string
	updates      *updates // nil for a copy that cannot update itself
}

// updates installs newer releases. A window of its own shows what it finds.
type updates struct {
	check        func()
	automatic    func() bool
	setAutomatic func(bool)
}

// platformSwitch is a switch the system draws.
type platformSwitch interface {
	ui.PlatformView
	bounds() ui.Size
	set(on bool)
	tint(r, g, b uint8)
	close()
}

const (
	modeSystem = "system"
	modeLight  = "light"
	modeDark   = "dark"
)

// preferences are the settings a view follows.
type preferences struct {
	notify, awake, glass, motion *ui.Signal[bool]
	mode                         *ui.Signal[string]
}

func newPreferences(c *config) preferences {
	mode := c.Appearance
	if mode != modeSystem && mode != modeLight {
		mode = modeDark
	}
	return preferences{
		notify: ui.NewSignal(!c.Silent), awake: ui.NewSignal(c.KeepAwake), glass: ui.NewSignal(!c.OpaqueSidebar), motion: ui.NewSignal(!c.StillAvatars),
		mode: ui.NewSignal(mode),
	}
}

func (a *app) savePreferences() {
	p := a.prefs
	a.cfg.Silent, a.cfg.KeepAwake, a.cfg.OpaqueSidebar, a.cfg.StillAvatars = !p.notify.Peek(), p.awake.Peek(), !p.glass.Peek(), !p.motion.Peek()
	a.cfg.Appearance = p.mode.Peek()
	a.save()
	a.holdAwake()
}

func (a *app) setMode(mode string) {
	a.prefs.mode.Set(mode)
	if a.system.setTheme != nil {
		a.system.setTheme(mode)
	}
	a.applyTheme()
	a.savePreferences()
}

func (a *app) applyTheme() { a.themeWindow(a.ui) }

func (a *app) themeWindow(c *ui.Context) {
	switch a.prefs.mode.Peek() {
	case modeLight:
		c.SetTheme(appTheme(false))
	case modeDark:
		c.SetTheme(appTheme(true))
	default:
		c.SetThemes(appTheme(false), appTheme(true))
	}
}

// holdAwake keeps the Mac awake while the app follows work, if the user wants.
func (a *app) holdAwake() {
	wanted := a.prefs.awake.Peek() && a.anyLive() && a.system.keepAwake != nil
	switch {
	case wanted && a.releaseAwake == nil:
		a.releaseAwake = a.system.keepAwake()
	case !wanted && a.releaseAwake != nil:
		a.releaseAwake()
		a.releaseAwake = nil
	}
}

// announce tells about a reply once, unless the user is looking at it.
func (a *app) announce(c *chat, t *turn) {
	if t.runID == "" || a.announced[t.runID] || !settled(t) {
		return
	}
	a.announced[t.runID] = true
	if a.viewing(c) || a.system.notify == nil || !a.prefs.notify.Peek() {
		return
	}
	_, answer := split(t.text.Peek(), t.ends.Peek())
	body := firstLine(strings.Trim(strings.TrimSpace(answer), "#*_ "))
	if t.outcome.Peek() != outcomeCompleted {
		body = "The work did not finish. Open the chat for details."
	}
	a.system.notify(c.title.Peek(), shorten(body, 160), func() { a.reopen(c) })
}

// reopen shows a chat from outside the window.
func (a *app) reopen(c *chat) {
	a.settings.Set("")
	if c.side != nil {
		a.show(c.side.parent)
		a.showSide(c.side.parent, c)
		return
	}
	if c.assistant == "" {
		a.show(c)
		return
	}
	for _, x := range a.assistants.Peek() {
		if x.key() == c.key {
			a.openAssistant(x)
		}
	}
}

func shorten(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return strings.TrimSpace(string(runes[:limit-1])) + "…"
	}
	return text
}

// toggle shows the system's switch, or a drawn one where there is none. changed
// runs after the user switched it.
func (a *app) toggle(label string, on *ui.Signal[bool], changed func()) {
	if a.system.newSwitch != nil {
		native, err := a.system.newSwitch(label, on.Peek(), func(v bool) {
			on.Set(v)
			changed()
		})
		if err == nil {
			ui.OnCleanup(native.close)
			c := ui.Current()
			ui.Effect(func() { native.set(on.Get()) })
			ui.Effect(func() {
				ground := c.Theme().Background
				native.tint(ground.R, ground.G, ground.B)
			})
			size := native.bounds()
			ui.NativeView(native).Style(s.Width(size.Width), s.Height(size.Height), s.NoShrink(true), s.AlignSelf(s.Center), s.Margin(0, -13, 0, 0))
			return
		}
	}
	ui.Box().Label(label).Role(ui.RoleSwitch).Checked(on).Focusable().Style(s.Width(38), s.Height(22), s.NoShrink(true), s.Padding(2), s.Radius(11), s.Align(s.Start), s.Cursor(s.CursorPointer),
		s.Background(colOutline), s.When(on, s.Background(colBlue), s.Align(s.End))).OnClick(func() {
		on.Set(!on.Peek())
		changed()
	}).Children(func() { ui.Box().Style(square(18), s.Radius(9), s.Background(s.Hex("#FFFFFF"))) })
}

// connector is the Soma sign-in of this Mac. It is made when first needed.
func (a *app) connector() *runtime.SomaConnector {
	if a.somaLink == nil {
		a.somaLink = a.back.runtime(a.back.home).OpenSomaConnector()
	}
	return a.somaLink
}

func (a *app) close() {
	for _, term := range a.terminals {
		_ = term.Close()
	}
	if a.pasteDir != "" {
		_ = os.RemoveAll(a.pasteDir)
	}
	if a.dropCopy != nil {
		a.dropCopy()
	}
	if a.somaLink != nil {
		a.somaLink.Close()
	}
	if a.releaseAwake != nil {
		a.releaseAwake()
	}
}
