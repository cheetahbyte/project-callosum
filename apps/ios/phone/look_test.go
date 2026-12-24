package phone

import (
	"strconv"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestAmberKeepsItsColorUnderDarkText(t *testing.T) {
	if amber := lookOf(runtime.AvatarItem{Color: "#F59E0B"}); amber.Bubble != "#F59E0B" || amber.Ink != "#171819" {
		t.Errorf("amber = %+v", amber)
	}
	if green := lookOf(runtime.AvatarItem{Color: "#10B981"}); green.Bubble == "#10B981" || green.Ink != "#FFFFFF" {
		t.Errorf("green = %+v", green)
	}
}

func TestBubbleColorIsReadableAndKeepsItsHue(t *testing.T) {
	for color, want := range map[string]string{"#FF8A3D": "orange", "#10b981": "green", "#8E8E93": "gray", "#1A237E": "kept"} {
		got := readable(color)
		v, err := strconv.ParseUint(got[1:], 16, 32)
		if err != nil {
			t.Fatal(err)
		}
		r, g, b := float64(v>>16&255)/255, float64(v>>8&255)/255, float64(v&255)/255
		if contrast := 1.05 / (luminance(r, g, b) + 0.05); contrast < bubbleContrast-0.05 {
			t.Errorf("%s becomes %s with contrast %.2f", color, got, contrast)
		}
		ok := map[string]bool{"orange": r > 0.75 && b < 0.2 && g < r, "green": g > r && g > b, "gray": max(r, g, b)-min(r, g, b) < 0.05, "kept": got == "#1A237E"}[want]
		if !ok {
			t.Errorf("%s becomes %s, want %s", color, got, want)
		}
	}
}
