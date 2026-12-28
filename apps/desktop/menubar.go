package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"regexp"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	menuWidth     = 340
	menuMaxHeight = 560
	menuHeader    = 84 // what the face and name cover
	menuEnd       = 8
	menuFace      = 42
	menuFaceTop   = 10
	menuTurns     = 30
	trayHeight    = 18
	trayBadgeRoom = 6
	trayScale     = 2
	trayLine      = 1.4
)

// menuBlur blurs messages more the further they scroll under the face. It works
// on the messages alone: a blur of what is behind an element would gather the
// tint of the panel until it covered the glass.
var menuBlur = shader.MustCompile(`package main

var Reach float

func LayerEffect(pos vec2) vec4 {
	depth := 1 - smoothstep(Reach*0.3, Reach, pos.y)
	radius := 11 * depth
	if radius < 0.4 {
		return layerAt(pos)
	}
	sum := vec4(0)
	total := 0.0
	for i := 0; i < 180; i++ {
		t := (float(i) + 0.5) / 180
		angle := float(i) * 2.39996
		weight := exp(-3 * t)
		sum += layerSample(pos+radius*sqrt(t)*vec2(cos(angle), sin(angle))) * weight
		total += weight
	}
	return sum / total * (1 - 0.35*depth)
}
`)

// menuBar is the state of the menu bar item and its panel. The panel shows the
// same chat as the main window.
type menuBar struct {
	shown, startHidden *ui.Signal[bool]
	assistant          *ui.Signal[string]
	open               bool
	chat               *chat // the one in the open panel
	scroll             ui.Element
	landed             *ui.Signal[bool] // the face is in the panel, not on its way
	name               *ui.Signal[float32]
}

// trayState is what the item in the menu bar shows.
type trayState struct {
	shown  bool
	name   string // "" without an assistant
	look   runtime.AvatarItem
	unread int
	open   bool
	// chevron is the opacity of the mark of an open item.
	chevron float64
}

func (t trayState) label() string {
	switch {
	case t.name == "":
		return "Callosum"
	case t.unread > 0:
		return fmt.Sprintf("Message %s, %d unread", t.name, t.unread)
	default:
		return "Message " + t.name
	}
}

func newMenuBar(c *config) menuBar {
	saved := menuBarConfig{}
	if c.MenuBar != nil {
		saved = *c.MenuBar
	}
	return menuBar{shown: ui.NewSignal(!saved.Hidden), startHidden: ui.NewSignal(saved.StartHidden), assistant: ui.NewSignal(saved.Assistant),
		landed: ui.NewSignal(true), name: ui.NewSignal(float32(1))}
}

func (a *app) saveMenuBar() {
	a.cfg.MenuBar = &menuBarConfig{Hidden: !a.menu.shown.Peek(), Assistant: a.menu.assistant.Peek(), StartHidden: a.menu.startHidden.Peek()}
	a.save()
	a.refreshTray()
}

// startsHidden is never true without the item, which would leave no way in.
func (a *app) startsHidden() bool { return a.menu.shown.Peek() && a.menu.startHidden.Peek() }

// menuTarget is the assistant the item stands for. A missing one of a paired
// host is never replaced by one that lives elsewhere.
func (a *app) menuTarget() (assistant, bool) {
	items, chosen := a.assistants.Get(), a.menu.assistant.Get()
	i := slices.IndexFunc(items, func(x assistant) bool { return x.key() == chosen })
	if i < 0 && !strings.Contains(chosen, "/") {
		i = slices.IndexFunc(items, func(x assistant) bool { return x.Host == "" })
	}
	if i < 0 {
		return assistant{}, false
	}
	return items[i], true
}

// refreshTray runs on each change instead of in an effect, because effects wait
// for frames and a hidden window draws none.
func (a *app) refreshTray() {
	if a.system.tray == nil {
		return
	}
	state := trayState{shown: a.menu.shown.Peek(), open: a.menu.open}
	if x, ok := a.menuTarget(); ok {
		state.name, state.look = x.Name, x.Avatar
		if c := a.helpers[x.key()]; c != nil {
			state.unread = c.unread.Peek()
		}
	}
	a.system.tray(state)
}

// viewing reports whether the user has a chat in front of them.
func (a *app) viewing(c *chat) bool {
	return a.menu.chat == c || ((a.current.Peek() == c || a.sideShown(c)) && (a.system.focused == nil || a.system.focused()))
}

func (a *app) raise() {
	if a.system.raise != nil {
		a.system.raise()
	}
}

// focused follows the main window coming to the front.
func (a *app) focused() {
	a.refresh()
	if a.settings.Peek() == "general" {
		a.refreshNotificationStatus()
	}
	if c := a.current.Peek(); c.assistant != "" {
		if c.unread.Peek() > 0 {
			a.markNew(c)
		}
		a.noteReplies(c)
	}
}

func (a *app) menuOpened() {
	a.menu.open = true
	if x, ok := a.menuTarget(); ok {
		c := a.assistantChat(x)
		a.markNew(c)
		a.menu.chat = c
		a.reopenQuestions(c)
		a.noteReplies(c)
		if c.live.Peek() == nil {
			a.load(c)
		}
	}
	a.refreshTray()
}

// menuMeasured reports whether the panel knows how tall its content is.
func (a *app) menuMeasured() bool {
	c := a.menu.chat
	return c == nil || len(c.turns.Peek()) == 0 || c.exchange > 0
}

func (a *app) menuClosed() {
	a.menu.open, a.menu.chat = false, nil
	a.refreshTray()
}

func (a *app) menuPanel() {
	c := ui.Current()
	a.themeWindow(c)
	vibrant := c.Vibrancy()
	c.Root().Style(s.Dynamic(func() s.Attr {
		if vibrant.Get() {
			return s.Background(colPanel)
		}
		return s.Background(colCanvas)
	}))
	target := ui.NewMemo(func() string {
		x, _ := a.menuTarget()
		return x.key()
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.TextColor(colText)).Children(func() {
		ui.Dynamic(func() {
			if c := a.helpers[target.Get()]; c != nil {
				a.menuChat(c)
				return
			}
			a.menuEmpty()
		})
	})
}

// flyingFace is the face between the icon and the panel. It turns from the
// icon's outline into the face in color.
func (a *app) flyingFace(c *chat, color *ui.Signal[float32], dark bool) func() {
	return func() {
		here := ui.Current()
		a.themeWindow(here)
		here.Root().Style(s.Background(s.Transparent))
		ink := s.Hex("#000000")
		if dark {
			ink = s.Hex("#FFFFFF")
		}
		outline, err := ui.ParseSVG([]byte(trayAvatar(c.look.Peek())))
		ui.Box().Style(square(menuFace)).Children(func() {
			if err == nil {
				ui.Icon(outline).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), square(menuFace), s.TextColor(ink), s.Opacity(func() float32 { return 1 - color.Get() }))
			}
			ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Opacity(color)).Children(func() { a.faceView(c, menuFace) })
		})
	}
}

func (a *app) menuEmpty() {
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(22), s.Gap(12)).Children(func() {
		ui.Text(func() string {
			if strings.Contains(a.menu.assistant.Get(), "/") {
				return "This assistant's host is not available. Check Hosts in Settings."
			}
			return "No assistant on this Mac yet. Choose another in General settings."
		}).Style(s.FontSize(13), s.TextColor(colMuted), s.LineHeight(1.4))
		settingButton("Open Callosum", a.raise)
	})
}

func (a *app) menuChat(c *chat) {
	recent := ui.NewMemoFunc(func() []*turn {
		turns := c.turns.Get()
		return turns[max(len(turns)-menuTurns, 0):]
	}, slices.Equal)
	openChat := func() {
		a.raise()
		a.reopen(c)
	}
	var latest ui.Reader[ui.Size]
	split := func(turns []*turn) int { return max(len(turns)-1, 0) }
	exchange := func(t *turn) { a.messengerTurn(c, t, onGlass) }
	key := func(t *turn) int { return t.id }
	scroll := ui.ScrollView().FollowEnd().Ref(&a.menu.scroll).Label("Conversation").
		Effect(menuBlur.Effect(shader.Options{Uniforms: map[string]any{"Reach": menuHeader + 8}})).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(menuHeader, 14, menuEnd, 14), s.Gap(10)).Children(func() {
			ui.Show(func() bool { return len(c.turns.Get()) > menuTurns }, func() {
				ui.Text("Earlier messages").Role(ui.RoleButton).Style(s.AlignSelf(s.Center), s.FontSize(12), s.TextColor(colLink), s.Cursor(s.CursorPointer)).OnClick(openChat)
			})
			ui.For(func() []*turn { return recent.Get()[:split(recent.Get())] }, key, exchange)
			latest = ui.Column().Style(s.Width(s.Fill)).Children(func() {
				ui.For(func() []*turn { return recent.Get()[split(recent.Get()):] }, key, exchange)
			}).Size()
		})
	})
	// The panel is as tall as the latest exchange. Earlier ones are above it.
	scroll.Style(s.Width(s.Fill), s.MinHeight(0), s.Dynamic(func() s.Attr {
		if height := latest.Get().Height; height > 0 {
			c.exchange = height
		}
		return s.Height(menuHeader + c.exchange + menuEnd)
	}))
	ui.Column().Style(s.Width(s.Fill), s.Padding(4, 12, 12, 12), s.NoShrink(true)).Children(func() {
		a.questionsView(c)
		problemView(c)
		a.messengerField(c, true).Focus()
	})
	ui.Column().Style(s.Position(s.Absolute), s.Top(menuFaceTop), s.Left(0), s.Right(0), s.Align(s.Center)).PassThrough(true).Children(func() {
		ui.Box().Style(s.When(func() bool { return !a.menu.landed.Get() }, s.Opacity(0))).Children(func() { a.faceView(c, menuFace) })
		ui.Text(c.title).Style(s.Opacity(a.menu.name), s.Margin(-5, 0, 0, 0), s.FontSize(15), s.FontWeight(s.Medium), s.Padding(4, 12), s.Radius(15), styleOnGlass, s.Background(colPill))
	})
	iconButton(iconPanel, "Open chat", 18, openChat).Style(s.Position(s.Absolute), s.Top(12), s.Right(12), square(36), s.Radius(18), s.TextColor(colText), styleOnGlass)
}

func (a *app) menuBarSettings() {
	settingGroup("Menu bar", func() {
		settingRow("Show in menu bar", "Message an assistant from the menu bar. Callosum keeps running when you close its window.", func() {
			a.toggle("Show in menu bar", a.menu.shown, a.saveMenuBar)
		})
		ui.Show(a.menu.shown, func() {
			settingRow("Assistant", "Whose chat opens from the menu bar", a.menuPicker)
			settingRow("Start without opening the window", "Launch Callosum into the menu bar only", func() {
				a.toggle("Start without opening the window", a.menu.startHidden, a.saveMenuBar)
			})
		})
	})
}

func (a *app) assistantLabel(x assistant) string {
	if h := a.host(x.Host); h != nil {
		return x.Name + " on " + h.title()
	}
	return x.Name
}

func (a *app) menuPicker() {
	open := ui.NewSignal(false)
	button := ui.Row().Label("Menu bar assistant").Role(ui.RoleButton).Style(stylePill, s.BorderWidth(1), s.BorderColor(colOutline), s.NoShrink(true)).OnClick(func() { open.Set(!open.Peek()) }).Children(func() {
		ui.Text(func() string {
			if x, ok := a.menuTarget(); ok {
				return a.assistantLabel(x)
			}
			return "Not available"
		}).Style(s.FontSize(13))
		iconView(iconForward, colMuted).Style(square(13), s.TextColor(colMuted), s.Rotate(90))
	})
	ui.PopoverBase(button, open, func(panel ui.Element) {
		panel.Style(stylePopover, s.Width(240))
		ui.Dynamic(func() {
			shown, _ := a.menuTarget()
			for _, x := range a.assistants.Get() {
				menuItem(a.assistantLabel(x), x.key() == shown.key(), func() {
					open.Set(false)
					a.menu.assistant.Set(x.key())
					a.saveMenuBar()
				})
			}
		})
	}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 6})
}

var pathNumber = regexp.MustCompile(`-?[0-9]*\.?[0-9]+(?:[eE][-+]?[0-9]+)?`)

// trayAvatar draws the outline of a look as large as the menu bar allows.
func trayAvatar(look runtime.AvatarItem) string {
	path, eyes, err := silhouette(look)
	left, top, side := 2.0, 2.0, 96.0
	outline := `<path d="` + path + `"/>`
	if err != nil {
		outline, eyes = avatarShape(look)
	} else if numbers := pathNumber.FindAllString(path, -1); len(numbers) > 1 {
		low, high := [2]float64{100, 100}, [2]float64{}
		for i, text := range numbers {
			v, _ := strconv.ParseFloat(text, 64)
			low[i%2], high[i%2] = min(low[i%2], v), max(high[i%2], v)
		}
		side = max(high[0]-low[0], high[1]-low[1], 1) * trayHeight / (trayHeight - trayLine - 0.6)
		left, top = (low[0]+high[0]-side)/2, (low[1]+high[1]-side)/2
	}
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="%g %g %g %g"><g fill="none" stroke="currentColor" stroke-width="%g" stroke-linejoin="round">%s</g><g fill="currentColor">%s</g></svg>`,
		left, top, side, side, trayLine*side/trayHeight, outline, eyes)
}

// trayPicture draws the item. Without a badge it is a template, which the
// system tints; with one it brings its own ink for a dark or light menu bar.
func trayPicture(state trayState, dark bool) (data []byte, template bool, width int, err error) {
	badge := state.unread > 0 && !state.open
	width = trayHeight
	if state.unread > 0 {
		width += trayBadgeRoom
	}
	ink := color.Color(color.Black)
	if badge && dark {
		ink = color.White
	}
	source := trayAvatar(state.look)
	if state.open {
		source = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 18 18"><polyline points="4.5 11 9 6.5 13.5 11" fill="none" stroke="currentColor" stroke-opacity="` + strconv.FormatFloat(state.chevron, 'f', 3, 64) + `" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg>`
	}
	picture := image.NewRGBA(image.Rect(0, 0, width*trayScale, trayHeight*trayScale))
	draws := func(source string, w int, over func(*image.RGBA)) {
		if err != nil {
			return
		}
		var svg *ui.SVG
		if svg, err = ui.ParseSVG([]byte(source)); err == nil {
			over(svg.Image(w*trayScale, trayHeight*trayScale, ink))
		}
	}
	mainWidth := trayHeight
	if state.open {
		mainWidth = width
	}
	draws(source, mainWidth, func(layer *image.RGBA) { draw.Draw(picture, layer.Bounds(), layer, image.Point{}, draw.Over) })
	if badge {
		text, pill := strconv.Itoa(state.unread), 12.0
		if state.unread > 9 {
			text, pill = "9+", 16
		}
		frame := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d">`, width, trayHeight)
		x := float64(width) - pill
		draws(frame+fmt.Sprintf(`<rect x="%g" y="-1" width="%g" height="14" rx="7"/></svg>`, x-1, pill+2), width, func(layer *image.RGBA) {
			// A gap keeps the badge apart from the avatar.
			for i := range picture.Pix {
				keep := 255 - int(layer.Pix[i|3])
				picture.Pix[i] = uint8(int(picture.Pix[i]) * keep / 255) //nolint:gosec // At most the byte it was.
			}
		})
		draws(frame+fmt.Sprintf(`<rect x="%g" width="%g" height="12" rx="6" fill="#0485FF"/><text x="%g" y="9.2" font-family="Helvetica" font-size="9" font-weight="bold" text-anchor="middle" fill="#FFFFFF">%s</text></svg>`,
			x, pill, x+pill/2, text), width, func(layer *image.RGBA) { draw.Draw(picture, layer.Bounds(), layer, image.Point{}, draw.Over) })
	}
	if err != nil {
		return nil, false, 0, err
	}
	var out bytes.Buffer
	err = png.Encode(&out, picture)
	return out.Bytes(), !badge, width, err
}
