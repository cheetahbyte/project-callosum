package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"sync"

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
	CacheDir() string
	InstallAPK(path string) error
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

type uiState struct {
	phone.State
	Update updateState `json:"update"`
}

func runBridge(screen screenSink) {
	wireBridge(screen, secretStore{}, mygo.App.Version(), os.Getenv(updateFeedVariable))
}

func wireBridge(screen screenSink, store phone.Credentials, version, feedURL string) {
	var mu sync.Mutex
	var latestPhone phone.State
	var hasPhone bool
	latestUpdate := updateState{Current: version, Status: "idle"}

	dirty := make(chan struct{}, 1)
	notify := func() {
		select {
		case dirty <- struct{}{}:
		default:
		}
	}

	updater := newAppUpdater(
		version,
		feedURL,
		screen.CacheDir(),
		func(st updateState) {
			mu.Lock()
			latestUpdate = st
			mu.Unlock()
			notify()
		},
		screen.InstallAPK,
	)
	mu.Lock()
	latestUpdate = updater.snapshot()
	mu.Unlock()

	app := phone.New(store, func(state phone.State) {
		mu.Lock()
		latestPhone = state
		hasPhone = true
		mu.Unlock()
		notify()
	})

	shown := make(chan struct{}, 1)
	go func() {
		<-shown
		for range dirty {
			mu.Lock()
			if !hasPhone {
				mu.Unlock()
				continue
			}
			snapshot := uiState{
				State:  latestPhone,
				Update: latestUpdate,
			}
			mu.Unlock()
			raw, err := json.Marshal(snapshot)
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
			perform(app, updater, x, shown)
		}
	}()
}

func perform(app *phone.App, updater *appUpdater, x uiAction, shown chan<- struct{}) {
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
		go updater.Check(context.Background(), true)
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
	case "check_update":
		go updater.Check(context.Background(), false)
	case "install_update":
		go updater.Install(context.Background())
	}
}
