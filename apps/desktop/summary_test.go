package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestSummaryShowsChangesAndSourcesOfTheChat(t *testing.T) {
	f := newFixture(t)
	f.write("greeting.txt", "goodbye\n")
	w := f.open()
	if w.HasText("Sources") {
		t.Fatal("a new chat has nothing to sum up")
	}
	path := draftFile(t, "brief.md")
	w.app.current.Peek().files.Set([]string{path})
	w.send("Read the brief")
	w.shows("Worked for")
	w.shows("Sources")
	w.shows("brief.md")
	w.shows(" · main")
	w.shows("+1")
	w.snapshot("summary")
	w.click("Uncommitted changes")
	w.shows("Collapse all diffs")
	if w.HasText("Sources") {
		t.Fatal("the summary takes room beside the changes")
	}
	w.click("Summary")
	w.shows("Sources")
	w.Advance(time.Second)
	w.snapshot("summary-over")
	w.Key(0, ui.KeyEscape)
	w.click("Hide review")
	w.click("Summary")
	w.until("no summary", func() bool { return !w.HasText("Sources") })

	again := f.open()
	again.shows("Read the brief")
	again.click("Read the brief")
	again.shows("Worked for")
	if again.HasText("Sources") {
		t.Error("the hidden summary came back")
	}
	again.click("Summary")
	again.shows("brief.md")
}

func TestCountsAreGrouped(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 9446: "9,446", 1234567: "1,234,567"} {
		if got := grouped(n); got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
}

func TestSummaryNamesTheProjectOfAChatInItsOwnCheckout(t *testing.T) {
	a := newApp(t.Context(), nil, &config{})
	c := newChat()
	c.id.Set("work")
	a.threads.Set([]projectThread{{ThreadItem: runtime.ThreadItem{ID: "work", Workspace: "/workspaces/b7p53svagw"}, Project: "/code/garden"}})
	if got := a.projectOf(c, "/workspaces/b7p53svagw"); got != "/code/garden" {
		t.Errorf("project: %s", got)
	}
}
