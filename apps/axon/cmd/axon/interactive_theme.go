package main

import "github.com/cheetahbyte/axon/internal/tui"

// setTheme applies the theme setting. Auto stays unshaded until the
// terminal reports its background or theme.
func (a *attachUI) setTheme(mode string) {
	switch mode {
	case "light":
		a.light, a.shade = true, tui.Shade(true)
	case "dark":
		a.shade = tui.Shade(false)
	default:
		a.themeAuto = true
	}
	a.screen.SetUserShade(a.shade)
}
