package main

import (
	"errors"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"github.com/cheetahbyte/axon/internal/tui"
)

// linkOpener names the program that opens a link. Empty means the platform's
// own: open on macOS, xdg-open elsewhere.
var linkOpener string

var errLinkScheme = errors.New("only http, https, and mailto links are opened")

func openerName() string {
	switch {
	case linkOpener != "":
		return linkOpener
	case runtime.GOOS == "darwin":
		return "open"
	}
	return "xdg-open"
}

// openLink starts the opener for raw, which is passed as one argument and
// never through a shell. The child is not waited for here.
func openLink(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
	default:
		return errLinkScheme
	}
	cmd := exec.Command(openerName(), raw) // #nosec G204 -- URL scheme validated above; passed as a single argument to platform opener
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// linkHost names where raw points, for the notice.
func linkHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "link"
	}
	if u.Host != "" {
		return cleanLine(u.Host)
	}
	if _, domain, ok := strings.Cut(u.Opaque, "@"); ok {
		domain, _, _ = strings.Cut(domain, "?")
		return cleanLine(domain)
	}
	return "link"
}

// click opens the link under a left click. A click opens it when the button
// is released on the cell where it was pressed, whatever modifier keys were
// held, since terminals differ in which of them they pass on; a drag does
// nothing.
func (a *attachUI) click(c tui.Click) {
	if !c.Release {
		a.press = &c
		return
	}
	p := a.press
	a.press = nil
	if p == nil || p.Col != c.Col || p.Row != c.Row {
		return
	}
	raw := a.screen.LinkAt(c.Col, c.Row)
	if raw == "" {
		return
	}
	if id, ok := tui.CallOf(raw); ok {
		a.openResult(id)
		return
	}
	switch err := openLink(raw); {
	case errors.Is(err, errLinkScheme):
		a.attachHint = "Only http, https, and mailto links open from a click"
	case err != nil:
		a.attachHint = sentence(err.Error())
	default:
		a.attachHint = "opened " + linkHost(raw)
	}
	a.drawPrompt()
}
