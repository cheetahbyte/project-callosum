package tui

import (
	"math"
	"strings"
)

const (
	logoWidth    = 48
	logoHeight   = 6
	minLogoWidth = 34
)

// StartHeader is the logo with the version below it, both centered in width:
// the logo's rows, then the version line, which is always the last row. A
// terminal narrower than the logo gets the version line alone, with the name.
func StartHeader(width int, version string, light bool) []string {
	return StartHeaderWithUpdate(width, version, light, false)
}

// StartHeaderWithUpdate adds the optional update notice beside the build label.
func StartHeaderWithUpdate(width int, version string, light, update bool) []string {
	name := escapeAll(version)
	if width < minLogoWidth {
		name = "axon " + name
	}
	if update {
		notice := "↑ axon update"
		if width >= 50 {
			notice = "↑ Update available: axon update"
		}
		if width >= 30 {
			name += "  ·  "
		} else {
			name = "axon "
		}
		name += StyleDimOff + "\x1b[32m" + notice + StyleFgOff
	}
	if width < minLogoWidth {
		return []string{StyleDim + truncate(name, max(1, width-1)) + StyleDimOff}
	}
	lines := signalLogo(width, light)
	pad := max(0, (width-displayWidth(name))/2)
	return append(lines, spaces(pad)+StyleDim+truncate(name, max(1, width-1-pad))+StyleDimOff)
}

// Four waves share two endpoints and a bright center.
func signalLogo(width int, light bool) []string {
	w := min(width, logoWidth)
	var cells [logoHeight][logoWidth]signalCell
	dot := func(x, y, brightness float64) {
		dx, dy := int(math.RoundToEven(float64(w)+x)), int(math.RoundToEven(11.5-y))
		c := &cells[dy/4][dx/2]
		c.bits |= braille[dx%2][dy%4]
		c.light = max(c.light, brightness)
	}
	span := float64(w - 4)
	for i := range 320 {
		u := float64(i) / 319
		glow := math.Exp(-signalSq((u - .5) / .09))
		amplitude := (8 + 2*glow) * signalSq(math.Sin(math.Pi*u))
		for j := range 4 {
			phase := 4*math.Pi*u + float64(j-1)*math.Pi/2
			dot((2*u-1)*span, amplitude*math.Sin(phase), .48+.14*float64(j)+.9*glow)
		}
	}
	for i := range 48 {
		sin, cos := math.Sincos(float64(i) * math.Pi / 24)
		dot(-span+2.2*cos, 2.2*sin, 1.25)
		dot(span+2.2*cos, 2.2*sin, 1.25)
	}
	rgb := trueColor()
	lines := make([]string, 0, logoHeight+1)
	for _, row := range cells {
		var b strings.Builder
		b.WriteString(spaces((width - w) / 2))
		for x, c := range row[:w] {
			if c.bits == 0 {
				b.WriteByte(' ')
				continue
			}
			color := signalMix(signalSteel, signalSilver, float64(x)/float64(w))
			for i, v := range color {
				if light {
					color[i] = max(0, min(255, int(float64(v)*.4/c.light)))
				} else {
					color[i] = max(0, min(255, int(float64(v)*c.light+max(0, c.light-1)*220)))
				}
			}
			ink := Color{uint8(color[0] & 0xff), uint8(color[1] & 0xff), uint8(color[2] & 0xff)}
			b.WriteString("\x1b[" + accentColor(ink, rgb) + "m")
			b.WriteRune(0x2800 + rune(c.bits))
		}
		lines = append(lines, b.String()+StyleFgOff)
	}
	return lines
}
