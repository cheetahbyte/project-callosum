package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
)

func TestLostRunIsFollowedAgainWithoutAnotherRequest(t *testing.T) {
	f := newFixture(t)
	release := f.hold()
	w := f.open()
	w.send("Keep going")
	w.until("accepted run", func() bool {
		live := w.app.current.Peek().live.Peek()
		return live != nil && live.runID != ""
	})
	c := w.app.current.Peek()
	lost := c.live.Peek()
	lost.stopFollowing()
	w.app.follow(c, lost, client.New(filepath.Join(f.home, "missing.sock")))
	w.shows("Disconnected, checking for the run")
	w.Advance(reconnectDelay)
	w.until("resumed run", func() bool { live := c.live.Peek(); return live != nil && live != lost })
	w.shows("Working for")
	release()
	w.shows("Hello ada.")
	w.shows("Worked for")
	if n := len(f.soma.Turns()); n != 1 {
		t.Errorf("the provider saw %d requests, want 1", n)
	}
}

func TestQuietTurnShowsItsLastActivity(t *testing.T) {
	at := time.Unix(1000, 0)
	turn := newTurn(1, "work")
	turn.started = at
	turn.heard.Set(at)
	turn.steps.Set([]step{{tool: "shell", id: "1", label: "Run tests", state: "running"}})
	operation := turn.steps.Peek()[0].title()
	if got := turn.status(at.Add(time.Second)); got != operation {
		t.Errorf("active status = %q, want %q", got, operation)
	}
	if got, want := turn.status(at.Add(2*time.Minute)), operation+" · last activity 2m 0s ago"; got != want {
		t.Errorf("quiet status = %q, want %q", got, want)
	}
}
