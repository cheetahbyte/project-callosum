package phone

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

const bubbleContrast = 4 // the least contrast of white text on an assistant's color

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Look draws an assistant: its color behind text, and the options its
// mascot is rendered with, without a size.
type Look struct {
	Bubble string `json:"bubble"`
	Ink    string `json:"ink"` // the text on Bubble
	Mascot string `json:"mascot"`
}

func lookOf(a runtime.AvatarItem) Look {
	color := "#8E8E93"
	if hexColor.MatchString(a.Color) {
		color = a.Color
	}
	options := map[string]any{"shape": a.Shape, "material": a.Material, "color": color}
	if custom := a.CustomAvatar; custom != nil {
		definition := *custom
		legacy := definition.Version == 0
		if legacy {
			definition.Version, definition.ID, definition.Name = 1, "custom", cmp.Or(definition.Name, "Custom")
		}
		if data, err := json.Marshal(definition); err == nil && legacy {
			options["shape"] = string(data)
		} else if err == nil {
			delete(options, "shape")
			options["definition"] = json.RawMessage(data)
		}
	}
	data, err := json.Marshal(options)
	if err != nil {
		data = []byte(`{"shape":"mug","material":"matte"}`)
	}
	look := Look{Bubble: color, Ink: "#171819", Mascot: string(data)}
	if !yellow(color) {
		look.Bubble, look.Ink = readable(color), "#FFFFFF"
	}
	return look
}

// yellow reports the hues that turn brown when darkened. They carry dark text.
func yellow(color string) bool {
	v, err := strconv.ParseUint(color[1:], 16, 32)
	if err != nil {
		return false
	}
	r, g, b := float64(v>>16&255), float64(v>>8&255), float64(v&255)
	return r > 180 && b < 0.6*g && g > 0.58*r && g < 1.15*r
}

// readable darkens a color until white text reads on it. It keeps the hue and
// saturation: mixing in black turns orange brown.
func readable(color string) string {
	v, err := strconv.ParseUint(color[1:], 16, 32)
	if err != nil {
		return color
	}
	r, g, b := float64(v>>16&255)/255, float64(v>>8&255)/255, float64(v&255)/255
	high, low := max(r, g, b), min(r, g, b)
	light, chroma := (high+low)/2, high-low
	saturation := 0.0
	if chroma > 0 {
		saturation = chroma / (1 - math.Abs(2*light-1))
	}
	for ; 1.05/(luminance(r, g, b)+0.05) < bubbleContrast; light -= 0.01 {
		next := (1 - math.Abs(2*light-1)) * saturation
		scale := func(x float64) float64 {
			if chroma == 0 {
				return light
			}
			return light - next/2 + (x-low)/chroma*next
		}
		high, low = max(r, g, b), min(r, g, b)
		chroma = high - low
		r, g, b = scale(r), scale(g), scale(b)
	}
	return fmt.Sprintf("#%02X%02X%02X", int(math.Round(r*255)), int(math.Round(g*255)), int(math.Round(b*255)))
}

func luminance(r, g, b float64) float64 {
	linear := func(x float64) float64 {
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}
