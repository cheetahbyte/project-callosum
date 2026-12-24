package main

import (
	"cmp"
	"os/user"
	"strings"
	"sync"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var accountName = sync.OnceValue(func() string {
	account, err := user.Current()
	if err != nil {
		return "Settings"
	}
	return cmp.Or(account.Name, account.Username, "Settings")
})

func initials(name string) string {
	var letters string
	words := strings.Fields(name)
	for i, word := range words {
		if i == 0 || i == len(words)-1 {
			_, size := utf8.DecodeRuneInString(word)
			letters += strings.ToUpper(word[:size])
		}
	}
	return letters
}

func accountFace() {
	ui.Box().Style(square(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.Background(colSelected)).Children(func() {
		ui.Text(initials(accountName())).Style(s.FontSize(8), s.FontWeight(s.Semibold), s.TextColor(colSecondary))
	})
}

// fadedText is one line that fades out where it does not fit.
func fadedText(text string) {
	black := s.RGB(0, 0, 0)
	ui.Row().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Overflow(s.Clip)).Mask(ui.Mask{Image: ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
		{Color: black, At: 0}, {Color: black, At: 0.88}, {Color: s.Transparent, At: 1},
	}}}).Children(func() {
		ui.Text(text).Style(s.FontSize(14), s.SingleLine(true), s.NoShrink(true))
	})
}
