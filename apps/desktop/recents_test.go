package main

import "testing"

func TestRecentsCollapseAndSearch(t *testing.T) {
	w := newFixture(t).open()
	w.shows("No chats")
	if _, ok := w.Find("New chat outside a project"); ok {
		t.Fatal("unexpected compose button in Recents")
	}
	w.click("Recents")
	w.Frame()
	if w.HasText("No chats") {
		t.Fatal("collapsed Recents still shows its empty state")
	}
	w.send("Plant roses")
	w.idle(1)
	w.onlySavedChat()
	w.click("New chat")
	w.Frame()
	if w.HasText("Plant roses") || !w.HasText("Projects") {
		t.Fatal(w.Texts())
	}
	w.click("Search chats")
	w.Frame()
	w.Type("roses")
	w.shows("Plant roses")
	w.click("Search chats")
	w.Frame()
	if w.HasText("Plant roses") {
		t.Fatal("search changed the collapsed state")
	}
	w.click("Recents")
	w.shows("Plant roses")
	w.click("Projects")
	w.Frame()
	if !w.HasText("Plant roses") {
		t.Fatal("Projects collapsed Recents")
	}
}
