package main

import (
	"testing"
)

func TestActivityTracksRunningChatsAndPreservesSearch(t *testing.T) {
	f := newFixture(t)
	w := f.open()
	w.send("Finished assignment")
	w.shows("Worked for")
	w.until("saved chat", func() bool { return len(w.app.threads.Peek()) == 1 })
	todays := func() (n int) {
		for _, text := range w.Texts() {
			if text == "Today" {
				n++
			}
		}
		return n
	}
	w.click("Activity view")
	w.until("the group of today", func() bool { return todays() == 2 })
	if w.HasText("Priority") {
		t.Fatal("a finished chat has priority")
	}
	if w.HasText("Recents") {
		t.Fatal("regular chat list is still visible")
	}
	w.click("Search chats")
	w.Frame()
	w.Type("Finished assignment")
	w.shows("Recents")
	w.click("Finished assignment")
	w.until("the group of today", func() bool { return todays() == 2 })

	release := f.hold()
	w.click("New chat")
	w.send("Live assignment")
	w.shows("Priority")
	w.shows("Working now")
	w.click("Live assignment")
	w.shows("Working for")
	release()
	w.until("no priority", func() bool { return !w.HasText("Priority") })
	w.click("Activity view")
	w.shows("Recents")
}
