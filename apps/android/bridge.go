package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"

	"github.com/egoist/mygo"

	"github.com/cheetahbyte/project-callosum/apps/ios/phone"
)

const (
	credential         = "host"
	invitationVariable = "CALLOSUM_INVITATION"
)

type screenSink interface {
	SetState(stateJSON string)
	OnAction(fn func(actionJSON string))
}

type secretStore struct{}

func (secretStore) Get() ([]byte, error) {
	data, err := mygo.Secrets.Get(credential)
	if errors.Is(err, mygo.ErrSecretNotFound) {
		return nil, nil
	}
	return data, err
}

func (secretStore) Set(secret []byte) error { return mygo.Secrets.Set(credential, secret) }
func (secretStore) Delete() error           { return mygo.Secrets.Delete(credential) }

type uiAction struct {
	Do       string `json:"do"`
	Text     string `json:"text"`
	Chat     string `json:"chat"`
	Question string `json:"question"`
	Option   string `json:"option"`
}

func runBridge(screen screenSink) {
	wireBridge(screen, secretStore{})
}

func wireBridge(screen screenSink, store phone.Credentials) {
	states := make(chan phone.State, 1)
	app := phone.New(store, func(state phone.State) {
		select {
		case <-states:
		default:
		}
		states <- state
	})
	shown := make(chan struct{}, 1)
	go func() {
		<-shown
		for state := range states {
			raw, err := json.Marshal(state)
			if err != nil {
				log.Printf("could not encode state: %v", err)
				continue
			}
			screen.SetState(string(raw))
		}
	}()
	actions := make(chan uiAction, 64)
	screen.OnAction(func(raw string) {
		var x uiAction
		if json.Unmarshal([]byte(raw), &x) == nil {
			actions <- x
		}
	})
	go func() {
		for x := range actions {
			perform(app, x, shown)
		}
	}()
}

func perform(app *phone.App, x uiAction, shown chan<- struct{}) {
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
