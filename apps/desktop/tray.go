package main

import (
	"log"
	"math"
	"reflect"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
)

// trayItem puts the app in the menu bar. It is used on the main thread only.
type trayItem struct {
	app      *app
	win      *mygo.Window
	tray     *mygo.Tray
	panel    *mygo.Window
	state    trayState
	choosing bool // a file dialog has the keyboard, and returns to the panel

	face      *mygo.Window // carries the face between the icon and the panel
	color     *ui.Signal[float32]
	pose      pose
	flight    int // changes as a flight begins or the panel closes
	chevron   float64
	isLeaving bool
	left      time.Time
}

const (
	flightStep   = 7 * time.Millisecond
	settleStep   = 9 * time.Millisecond
	settleSteps  = 28
	steadySteps  = 4
	speck        = 0.004
	faceHandover = 60 * time.Millisecond
	tapTime      = 300 * time.Millisecond
)

func (t *trayItem) show(state trayState) {
	if !state.shown {
		if t.tray != nil {
			t.closePanel()
			t.tray.Destroy()
			t.tray = nil
		}
		return
	}
	if t.tray == nil {
		tray, err := mygo.NewTray(mygo.TrayOptions{ID: "assistant"})
		if err != nil {
			log.Printf("menu bar item: %v", err)
			return
		}
		t.tray = tray
		tray.OnClick(t.toggle)
		tray.OnFileDrop(t.dropFiles)
		tray.OnRightClick(t.popUpMenu)
		tray.OnAppearanceChange(t.draw)
	}
	t.tray.SetFileDropEnabled(state.name != "")
	state.chevron = t.chevron
	if reflect.DeepEqual(state, t.state) {
		return
	}
	t.state = state
	t.draw()
}

func (t *trayItem) dropFiles(paths []string) {
	if _, ok := t.app.menuTarget(); !ok || t.isLeaving {
		return
	}
	if t.panel == nil {
		t.open()
	}
	if c := t.app.menu.chat; c != nil {
		addFiles(c, paths)
	}
}

func (t *trayItem) draw() {
	if t.tray == nil {
		return
	}
	picture, template, width, err := trayPicture(t.state, t.tray.Dark())
	if err == nil {
		err = t.tray.SetIconSize(picture, template, width, trayHeight)
	}
	if err != nil {
		log.Printf("menu bar icon: %v", err)
		t.tray.SetTitle("Callosum")
	}
	t.tray.SetAccessibilityLabel(t.state.label())
	markTray(t.state.open)
}

func (t *trayItem) toggle() {
	// A quick tap takes the keyboard from the panel, which closes it, before its
	// click arrives here. That click must not open the panel again.
	if t.isLeaving || time.Since(t.left) < tapTime {
		return
	}
	if t.panel != nil {
		t.leave()
		return
	}
	t.open()
}

func (t *trayItem) open() {
	a := t.app
	t.chevron = 0
	a.menuOpened()
	a.menu.landed.Set(a.menu.chat == nil)
	a.menu.name.Set(0)
	panel := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: t.tray, Placement: mygo.PlacementBottom, Gap: 4,
		Width: menuWidth, Height: menuHeader + composerRow, FitContent: true, MinWidth: menuWidth, MaxWidth: menuWidth, MaxHeight: menuMaxHeight,
		Focusable: true, Shadow: true, Vibrancy: mygo.VibrancyGlass, CornerRadius: 28, Hidden: true,
		Content: ui.View(a.menuPanel),
	})
	t.panel = panel
	panel.OnClose(func(e *mygo.CloseEvent) {
		if e.Quitting {
			return
		}
		e.PreventDefault()
		if !t.choosing {
			t.leave()
		}
	})
	panel.OnClosed(t.closed)
	if a.menu.chat != nil {
		rest := t.faceRest()
		t.color.Set(0)
		t.face = mygo.NewWindow(mygo.WindowOptions{
			Position: &mygo.Point{X: rest.X, Y: rest.Y}, Width: menuFace, Height: menuFace, Hidden: true, Frameless: true, Transparent: true,
			DisableFocus: true, DisableResize: true, DisableShadow: true, SkipTaskbar: true, IgnoreMouseEvents: true, AlwaysOnTop: true,
			Content: ui.View(a.flyingFace(a.menu.chat, t.color, t.tray.Dark())),
		})
		floatOverMenuBar(t.face.NativeHandle())
		t.face.SetOpacity(0)
		t.face.ShowInactive()
	}
	panel.SetOpacity(0)
	panel.Show()
	t.flight++
	t.take(arriving(0))
	// A window that is transparent draws nothing. A speck behind the icon does.
	icon := t.tray.Bounds()
	placeWindow(panel.NativeHandle(), float64(icon.X)+float64(icon.Width)/2, float64(icon.Y)+float64(icon.Height)/2, speck)
	panel.SetOpacity(1)
	t.settle(func() {
		// The window server applies a scale before AppKit an opacity.
		panel.SetOpacity(0)
		t.after(2*settleStep, func() { t.fly(arriving, 0, arriveTime, t.arrived) })
	})
}

// settle waits, too small to see, for the panel to take the size of its content,
// which it learns as it draws. Resizing on the way would show it stretched.
func (t *trayItem) settle(done func()) {
	height, steady, waited := 0, 0, 0
	var look func()
	look = func() {
		now := t.panel.Bounds().Height
		if steady++; now != height || !t.app.menuMeasured() {
			height, steady = now, 0
		}
		if waited++; steady >= steadySteps || waited >= settleSteps {
			done()
			return
		}
		t.after(settleStep, look)
	}
	look()
}

func (t *trayItem) arrived() {
	t.app.menu.landed.Set(true)
	t.after(faceHandover, func() {
		if t.face != nil {
			t.face.SetOpacity(0)
		}
	})
}

// leave closes the panel the way it came, from wherever it is.
func (t *trayItem) leave() {
	if t.panel == nil || t.isLeaving {
		return
	}
	t.isLeaving, t.left = true, time.Now()
	t.fly(leaving, turnedBack(t.pose), leaveTime, t.closePanel)
	if t.face != nil {
		t.app.menu.landed.Set(false)
	}
}

func (t *trayItem) closePanel() {
	if t.panel != nil {
		t.panel.Destroy()
	}
}

func (t *trayItem) closed() {
	t.flight++
	if t.face != nil {
		t.face.Destroy()
	}
	t.panel, t.face, t.choosing, t.isLeaving = nil, nil, false, false
	t.app.menu.landed.Set(true)
	t.app.menu.name.Set(1)
	t.app.menuClosed()
}

// after runs fn on the main thread unless another flight began or the panel closed.
func (t *trayItem) after(wait time.Duration, fn func()) {
	flight := t.flight
	time.AfterFunc(wait, func() {
		t.win.Update(func() {
			if flight == t.flight {
				fn()
			}
		})
	})
}

// fly moves the panel through the poses of a way, which lasts for the time total.
func (t *trayItem) fly(way func(time.Duration) pose, from, total time.Duration, done func()) {
	t.flight++
	if t.app.ui.Preferences().ReduceMotion {
		full := way
		from, total = 0, fadeTime
		way = func(at time.Duration) pose {
			p := atRest
			p.card = ramp(at.Seconds(), 0, fadeTime.Seconds())
			if full(leaveTime).card < 1 {
				p.card = 1 - p.card
			}
			p.chevron = p.card
			return p
		}
	}
	began := time.Now().Add(-from)
	var step func()
	step = func() {
		at := time.Since(began)
		t.take(way(at))
		if at >= total {
			done()
			return
		}
		t.after(flightStep, step)
	}
	step()
}

// take puts the panel, the face and the icon in a pose.
func (t *trayItem) take(p pose) {
	t.pose = p
	icon, card := t.tray.Bounds(), t.panel.Bounds()
	x, y := float64(icon.X)+float64(icon.Width)/2, float64(icon.Y)+float64(icon.Height)/2
	placeWindow(t.panel.NativeHandle(), x-p.scale*(x-float64(card.X)), float64(card.Y), p.scale)
	t.panel.SetOpacity(p.card)
	t.app.menu.name.Set(float32(p.name))
	if t.face != nil {
		rest := t.faceRest()
		size := mix(trayHeight, menuFace, p.size)
		midX, midY := mix(x, float64(rest.X)+menuFace/2, p.travel), mix(y, float64(rest.Y)+menuFace/2, p.travel)
		placeWindow(t.face.NativeHandle(), midX-size/2, midY-size/2, size/menuFace)
		t.face.SetOpacity(1)
		t.color.Set(float32(p.color))
	}
	if chevron := math.Round(p.chevron*8) / 8; chevron != t.chevron {
		t.chevron = chevron
		t.state.chevron = chevron
		t.draw()
	}
}

// faceRest is where the face is in the open panel.
func (t *trayItem) faceRest() mygo.Rectangle {
	card := t.panel.Bounds()
	return mygo.Rectangle{X: card.X + (card.Width-menuFace)/2, Y: card.Y + menuFaceTop, Width: menuFace, Height: menuFace}
}

func (t *trayItem) popUpMenu() {
	t.closePanel()
	// With a menu set for good, a click would open it instead of the panel.
	items := []*mygo.MenuItem{
		{Label: "Open Callosum", Click: func(*mygo.MenuItem, *mygo.Window) { t.raise() }},
		{Label: "Settings…", Click: func(*mygo.MenuItem, *mygo.Window) {
			t.raise()
			t.win.Update(func() { t.app.openSettings("general") })
		}},
	}
	if t.app.system.updates != nil {
		items = append(items, updater.MenuItem())
	}
	items = append(items, mygo.Separator(), &mygo.MenuItem{Label: "Quit Callosum", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }})
	t.tray.SetMenu(mygo.NewMenu(items))
	defer t.tray.SetMenu(nil)
	t.tray.PopUpMenu()
}

// raise shows the main window, and the Dock icon the app lacks when it started
// in the menu bar.
func (t *trayItem) raise() {
	t.closePanel()
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	t.win.Show()
	t.win.Focus()
	mygo.App.Focus()
}

// closeWindow only hides the main window while the app is in the menu bar: its
// view reads the assistants and follows their work.
func (t *trayItem) closeWindow(e *mygo.CloseEvent) {
	if e.Quitting || t.tray == nil {
		return
	}
	e.PreventDefault()
	if !t.win.IsFullScreen() {
		t.win.Hide()
		return
	}
	var off func()
	off = t.win.OnLeaveFullScreen(func() {
		off()
		t.win.Hide()
	})
	t.win.SetFullScreen(false)
}

// chooseFiles asks in the open panel if there is one, else in the main window.
func (t *trayItem) chooseFiles(done func([]string)) {
	parent := t.win
	if t.panel != nil {
		parent, t.choosing = t.panel, true
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: parent, Multiple: true, ButtonLabel: "Attach"})
		t.win.Update(func() {
			t.choosing = false
			if err != nil {
				t.app.notice.Set(err.Error())
				return
			}
			done(paths)
		})
	}()
}

// saveFile asks where a copy goes, as chooseFiles does, and writes only there.
func (t *trayItem) saveFile(name string, data []byte, done func(error)) {
	parent := t.win
	if t.panel != nil {
		parent, t.choosing = t.panel, true
	}
	go func() {
		err := saveCopy(parent, name, data)
		t.win.Update(func() {
			t.choosing = false
			done(err)
		})
	}()
}
