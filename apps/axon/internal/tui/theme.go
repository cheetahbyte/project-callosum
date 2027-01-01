package tui

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Foreground colors are SGR parameters of the terminal's own palette, so the
// user's theme decides the actual colors.
const (
	ColorRed     = "31"
	ColorDefault = "39"
	ColorGreen   = "32"
	ColorYellow  = "33"
)

const (
	// StyleWarm sets the foreground to the terminal's yellow.
	StyleWarm = "\x1b[" + ColorYellow + "m"
	// StyleFgOff resets the foreground to the terminal default.
	StyleFgOff = "\x1b[39m"
	// StyleDimOff turns off dim text.
	StyleDimOff = styleDimOff
)

// DefaultAccent is a soft violet.
const DefaultAccent = "#A78BFA"

func trueColor() bool {
	ct := os.Getenv("COLORTERM")
	return ct == "truecolor" || ct == "24bit"
}

// nearest256 is the index of the 6x6x6 cube color closest to c.
func nearest256(c Color) int {
	level := [6]int{0, 95, 135, 175, 215, 255}
	want := [3]int{int(c.R), int(c.G), int(c.B)}
	best, bestDist := 16, 1<<30
	for i := 16; i < 232; i++ {
		got := [3]int{level[(i-16)/36], level[(i-16)/6%6], level[(i-16)%6]}
		d := 0
		for k := range got {
			d += (got[k] - want[k]) * (got[k] - want[k])
		}
		if d < bestDist {
			best, bestDist = i, d
		}
	}
	return best
}

// accentColor is the SGR parameters of c as a foreground color: 24-bit color
// when COLORTERM says the terminal has it, the nearest 256-color index
// otherwise.
func accentColor(c Color, truecolor bool) string {
	if truecolor {
		return fmt.Sprintf("38;2;%d;%d;%d", c.R, c.G, c.B)
	}
	return "38;5;" + strconv.Itoa(nearest256(c))
}

func parseHex(hex string) (Color, bool) {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) != 6 {
		return Color{}, false
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return Color{}, false
	}
	return Color{uint8((n >> 16) & 0xff), uint8((n >> 8) & 0xff), uint8(n & 0xff)}, true
}

var (
	// AccentColor is for Segment.Color.
	AccentColor = defaultAccent()
	// StyleAccent sets the foreground to the current accent color.
	StyleAccent = "\x1b[" + AccentColor + "m"
)

func defaultAccent() string {
	c, _ := parseHex(DefaultAccent)
	return accentColor(c, trueColor())
}

// SetAccent makes hex ("#RRGGBB") the accent and reports whether it parsed;
// an empty or malformed value keeps the current accent.
func SetAccent(hex string) bool {
	c, ok := parseHex(hex)
	if !ok {
		return false
	}
	AccentColor = accentColor(c, trueColor())
	StyleAccent = "\x1b[" + AccentColor + "m"
	return true
}

// ThemeChange is a terminal's explicit dark or light notification.
type ThemeChange uint8

const (
	// ThemeDark indicates that the terminal switched to a dark theme.
	ThemeDark ThemeChange = 1
	// ThemeLight indicates that the terminal switched to a light theme.
	ThemeLight ThemeChange = 2
)

// Color is a terminal color reported by the terminal itself.
type Color struct{ R, G, B uint8 }

// IsLight reports whether c is closer to white than to black, by relative
// luminance.
func (c Color) IsLight() bool {
	return 0.2126*float64(c.R)+0.7152*float64(c.G)+0.0722*float64(c.B) > 127.5
}

// Shade is the SGR sequence of the background of the input box and of the
// message blocks: a gray slightly darker than white for a light terminal and
// slightly lighter than black for a dark one. It uses 24-bit color when
// COLORTERM says the terminal has it, and the nearest 256-color gray index
// otherwise.
func Shade(light bool) string {
	r, n := 52, 237
	if light {
		r, n = 238, 255
	}
	if ct := os.Getenv("COLORTERM"); ct == "truecolor" || ct == "24bit" {
		g := strconv.Itoa(r)
		return "\x1b[48;2;" + g + ";" + g + ";" + g + "m"
	}
	return "\x1b[48;5;" + strconv.Itoa(n) + "m"
}

const bgReplyPrefix = "\x1b]11;"

// parseBackground reads the payload of an OSC 11 reply, "rgb:RRRR/GGGG/BBBB"
// with one to four hex digits per component.
func parseBackground(payload string) (Color, bool) {
	spec, ok := strings.CutPrefix(payload, "rgb:")
	if !ok {
		return Color{}, false
	}
	parts := strings.Split(spec, "/")
	if len(parts) != 3 {
		return Color{}, false
	}
	var out [3]uint8
	for i, p := range parts {
		if len(p) < 1 || len(p) > 4 {
			return Color{}, false
		}
		v, err := strconv.ParseUint(p, 16, 16)
		if err != nil {
			return Color{}, false
		}
		hi := uint64(1)<<(4*len(p)) - 1
		out[i] = uint8(((v*255 + hi/2) / hi) & 0xff)
	}
	return Color{out[0], out[1], out[2]}, true
}
