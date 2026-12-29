package main

import (
	"cmp"
	"fmt"
	"image"
	"log"
	"regexp"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const (
	mascotPixels  = 128
	idleFrame     = time.Second / 15
	workingFrame  = time.Second / 24
	bubbleShading = 4 // the least contrast of white text on an assistant's color
)

var (
	pathData   = regexp.MustCompile(`^[A-Za-z0-9\s,.+-]+$`)
	hexColor   = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	paletteHex = regexp.MustCompile(`^#(?:[0-9A-Fa-f]{6}|[0-9A-Fa-f]{3})$`)
)

// avatarShape is the look in the mascot's 100 by 100 space: the outline and
// eyes of a custom one, or a plain face for a built-in shape.
func avatarShape(look runtime.AvatarItem) (outline, eyes string) {
	outline = `<circle cx="50" cy="50" r="40"/>`
	x, y, spacing, scale := 50.0, 46.0, 25.0, 1.0
	if custom := look.CustomAvatar; custom != nil && pathData.MatchString(custom.Body.Path) {
		outline = `<path d="` + custom.Body.Path + `"/>`
		x, y, spacing, scale = custom.Eyes.X, custom.Eyes.Y, custom.Eyes.Spacing, cmp.Or(custom.Eyes.Scale, 1)
	}
	for _, side := range []float64{-0.5, 0.5} {
		eyes += fmt.Sprintf(`<ellipse cx="%g" cy="%g" rx="%g" ry="%g"/>`, x+side*spacing, y, 4*scale, 7*scale)
	}
	return outline, eyes
}

func avatarSVG(attributes, body string) *ui.SVG {
	svg, err := ui.ParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="2 2 96 96" ` + attributes + `>` + body + `</svg>`))
	if err != nil {
		return iconChat.get()
	}
	return svg
}

func (c *chat) setAvatar(look runtime.AvatarItem) {
	c.avatarProblem.Set(look.Problem)
	look.Problem = ""
	c.look.Set(look)
}

// avatarIcon draws a look as lines. Overlapping parts of a custom body are merged
// first, or their edges would cross inside it.
func avatarIcon(look runtime.AvatarItem) *ui.SVG {
	outline, eyes := avatarShape(look)
	if look.CustomAvatar != nil {
		if path, _, err := silhouette(look); err == nil {
			outline = `<path d="` + path + `"/>`
		}
	}
	return avatarSVG(`fill="none" stroke="currentColor" stroke-width="7" stroke-linejoin="round"`, outline+`<g fill="currentColor" stroke="none">`+eyes+`</g>`)
}

func presetPicture(look runtime.AvatarItem) *ui.SVG {
	outline, eyes, err := silhouette(look)
	if err != nil {
		return nil
	}
	return avatarSVG(`fill="`+avatarHex(look)+`"`, `<path d="`+outline+`"/><g fill="#171819">`+eyes+`</g>`)
}

func avatarPicture(look runtime.AvatarItem) *ui.SVG {
	if look.CustomAvatar == nil && look.Shape != "" {
		if pic := presetPicture(look); pic != nil {
			return pic
		}
	}
	outline, eyes := avatarShape(look)
	if custom := look.CustomAvatar; custom != nil && custom.AvatarDetails != nil {
		for _, feature := range custom.Features {
			fill := custom.Palette[feature.Fill]
			if feature.Fill == "body" && fill == "" {
				fill = avatarHex(look)
			}
			if pathData.MatchString(feature.Path) && paletteHex.MatchString(fill) {
				outline += `<path fill="` + fill + `" d="` + feature.Path + `"/>`
			}
		}
		if m := custom.Mouth; m != nil {
			outline += fmt.Sprintf(`<path fill="none" stroke="#171819" stroke-width="2" stroke-linecap="round" d="M%g %g Q%g %g %g %g"/>`, m.X-m.Width/2, m.Y, m.X, m.Y+0.4*m.Width, m.X+m.Width/2, m.Y)
		}
	}
	return avatarSVG(`fill="`+avatarHex(look)+`"`, outline+`<g fill="#171819">`+eyes+`</g>`)
}

func avatarHex(look runtime.AvatarItem) string {
	if hexColor.MatchString(look.Color) {
		return look.Color
	}
	return "#8e8e93"
}

// bubbleColor is the assistant's color, darkened until white text reads on it.
func bubbleColor(look runtime.AvatarItem) s.Color {
	color := s.Hex(avatarHex(look))
	for range 20 {
		if 1.05/(luminance(color)+0.05) >= bubbleShading {
			break
		}
		color = color.Mix(s.Hex("#000000"), 0.06)
	}
	return color
}

func luminance(c s.Color) float64 {
	linear := func(v uint8) float64 {
		x := float64(v) / 255
		return x * x * (0.7 + 0.3*x)
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

type mascotRenderer interface {
	render(working bool, now time.Time) (*image.RGBA, error)
	close()
}

// face animates an assistant's mascot. Painting it asks for the next frame, so
// a hidden face renders nothing.
type face struct {
	app      *app
	chat     *chat
	look     runtime.AvatarItem
	bitmap   *ui.Bitmap
	ready    *ui.Signal[bool]
	renderer mascotRenderer
	busy     bool
	retired  bool
	working  bool
	last     time.Time
}

func (a *app) faceView(c *chat, size float32) {
	ui.DynamicOn(c.look.Get, func(look runtime.AvatarItem) { a.face(c, look).view(size) })
}

func (a *app) face(c *chat, look runtime.AvatarItem) *face {
	if f := a.faces[c.key]; f != nil {
		if f.look == look {
			return f
		}
		f.retire()
	}
	f := &face{app: a, chat: c, look: look, ready: ui.NewSignal(false), busy: true}
	a.faces[c.key] = f
	go func() {
		renderer, err := newMascot(f.look, mascotPixels)
		var frame *image.RGBA
		if err == nil {
			frame, err = renderer.render(false, time.Now())
		}
		if err != nil {
			if renderer != nil {
				renderer.close()
			}
			log.Printf("showing a still avatar: %v", err)
			return
		}
		a.ui.Post(func() {
			if f.retired {
				go renderer.close()
				return
			}
			f.renderer, f.bitmap, f.busy = renderer, ui.NewBitmap(frame), false
			f.ready.Set(true)
		})
	}()
	return f
}

func (f *face) retire() {
	f.retired = true
	if f.renderer != nil && !f.busy {
		go f.renderer.close()
	}
}

func (f *face) view(size float32) {
	ui.Show(f.ready, func() {
		ui.Box().Style(square(size)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Image(f.bitmap, r, ui.Contain)
			f.next(p.ReduceMotion() || !f.app.prefs.motion.Peek())
		})
	}, func() {
		ui.Image(avatarPicture(f.look)).Fit(ui.Contain).Style(square(size))
	})
}

func (f *face) next(still bool) {
	working := f.chat.live.Peek() != nil
	if f.retired || f.busy || (still && working == f.working) {
		return
	}
	f.busy, f.working = true, working
	interval := idleFrame
	if working {
		interval = workingFrame
	}
	wait := interval - time.Since(f.last)
	go func() {
		time.Sleep(wait)
		frame, err := f.renderer.render(working, time.Now())
		f.app.ui.Post(func() {
			if f.retired {
				go f.renderer.close()
				return
			}
			if err != nil {
				log.Printf("keeping the last avatar frame: %v", err)
				return
			}
			f.busy, f.last = false, time.Now()
			f.bitmap.Update(frame)
		})
	}()
}
