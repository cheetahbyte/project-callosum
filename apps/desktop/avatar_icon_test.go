//go:build darwin

package main

import (
	"image/color"
	"os"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/history"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestAvatarIconMergesOverlappingParts(t *testing.T) {
	if os.Getenv("BOT_MASCOT_DYLIB") == "" {
		t.Skip("needs the native renderer in BOT_MASCOT_DYLIB")
	}
	look := runtime.AvatarItem{CustomAvatar: &history.CustomAvatar{
		Version: 2, ID: "bear", Name: "Bear",
		Body: history.AvatarBody{Path: "M50 20C71 20 86 34 86 54C86 75 71 88 50 88C29 88 14 75 14 54C14 34 29 20 50 20ZM26 11C34 11 41 17 41 25C41 33 34 40 26 40C17 40 11 33 11 25C11 17 17 11 26 11ZM74 11C83 11 89 17 89 25C89 33 83 40 74 40C66 40 59 33 59 25C59 17 66 11 74 11Z"},
		Eyes: history.AvatarEyes{X: 50, Y: 46, Spacing: 25, Scale: 1},
	}}
	const scale = 4
	picture := avatarIcon(look).Image(96*scale, 96*scale, color.Black)
	alpha := func(x, y int) uint8 { return picture.RGBAAt((x-2)*scale, (y-2)*scale).A }
	if alpha(50, 20) == 0 {
		t.Error("the top of the head has no outline")
	}
	// The ears' lower edges run through the head here.
	for _, p := range [][2]int{{26, 40}, {74, 40}} {
		if a := alpha(p[0], p[1]); a != 0 {
			t.Errorf("a line crosses the head at %v (alpha %d)", p, a)
		}
	}
}
