// Package native shows the phone app in SwiftUI and brings back what the user
// does.
package native

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/apps/ios/phone"
)

const (
	credential = "host"
	// invitationVariable pairs an app that a developer launches, where the
	// simulator has no clipboard.
	invitationVariable = "CALLOSUM_INVITATION"
)

type keychain struct{}

func (keychain) Get() ([]byte, error) {
	data, err := mygo.Secrets.Get(credential)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, nil
	}
	return data, err
}

func (keychain) Set(secret []byte) error { return mygo.Secrets.Set(credential, secret) }
func (keychain) Delete() error           { return mygo.Secrets.Delete(credential) }

type action struct {
	Do       string `json:"do"`
	Text     string `json:"text"`
	Chat     string `json:"chat"`
	Question string `json:"question"`
	Option   string `json:"option"`
}

// Run connects the app to its interface.
func Run() {
	host := mygo.Native("callosum")
	states := make(chan phone.State, 1)
	app := phone.New(keychain{}, func(state phone.State) {
		select { // only the newest state matters; this is the only sender
		case <-states:
		default:
		}
		states <- state
	})
	shown := make(chan struct{}, 1)
	go func() {
		<-shown
		for state := range states {
			if err := host.Call(context.Background(), "state", state, nil); err != nil {
				log.Printf("could not show the state: %v", err)
			}
		}
	}()
	actions := make(chan action, 64)
	host.On("action", func(data []byte) {
		var x action
		if json.Unmarshal(data, &x) == nil {
			actions <- x
		}
	})
	go func() {
		for x := range actions {
			perform(app, x, shown)
		}
	}()
}

func perform(app *phone.App, x action, shown chan<- struct{}) {
	switch x.Do {
	case "shown":
		select {
		case shown <- struct{}{}:
		default:
		}
		app.SetActive(true)
		if invitation := os.Getenv(invitationVariable); invitation != "" {
			app.Pair(invitation)
		}
	case "foreground":
		app.SetActive(true)
	case "background":
		app.SetActive(false)
	case "pair":
		app.Pair(x.Text)
	case "unpair":
		app.Unpair()
	case "refresh":
		app.Refresh()
	case "open":
		app.Open(x.Chat)
	case "close":
		app.Close()
	case "send":
		app.Send(x.Text)
	case "stop":
		app.Stop()
	case "answer":
		app.Answer(x.Question, x.Option, x.Text)
	}
}

// Show mounts the interface in the current view.
func Show(w *mygo.Window) {
	view, err := mygo.NewPluginView(w, "callosum", nil)
	if err != nil {
		ui.Text(err.Error())
		return
	}
	ui.OnCleanup(view.Destroy)
	ui.WebView(view).Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))
}
