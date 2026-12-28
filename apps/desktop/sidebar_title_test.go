package main

import (
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestBackgroundSidebarTitle(t *testing.T) {
	f := newFixture(t)
	const prompt = "Can you check why pressing return loses a draft after reconnect?"
	const title = "Draft recovery"
	var calls atomic.Int32
	release := make(chan struct{})
	f.titleModel.Store(true)
	f.mu.Lock()
	f.script = func(req wire.StreamRequest) string {
		if req.Request.Model != "deepseek-v4.1-flash" {
			return doneReply
		}
		calls.Add(1)
		select {
		case <-release:
		case <-t.Context().Done():
		}
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q}],"stopReason":"stop"}`, title)
	}
	f.mu.Unlock()
	w := f.open()
	w.send(prompt)
	w.idle(1)
	w.shows("All done.")
	if got := w.onlySavedChat().Title; got != prompt {
		t.Fatalf("pending title = %q", got)
	}
	w.click("New chat")
	w.click("Chats of " + filepath.Base(f.project))
	w.Frame()
	close(release)
	w.until("title in Projects and Recents without a second message", func() bool {
		w.Advance(assistantPoll)
		count := 0
		for _, text := range w.Texts() {
			if text == title {
				count++
			}
		}
		return count == 2
	})
	again := f.open()
	again.shows(title)
	if err := again.Hover(title); err != nil {
		t.Fatal(err)
	}
	again.Advance(time.Second)
	again.shows(prompt)
	again.click("Search chats")
	again.Type("pressing return")
	again.Frame()
	if matches := again.app.matching(); len(matches) != 1 || matches[0].Title != title {
		t.Fatalf("lost original search: %+v", matches)
	}
	if results := again.app.paletteResults("pressing return"); len(results) != 1 || results[0].title != title {
		t.Fatalf("lost palette match: %+v", results)
	}
	again.click(title)
	again.shows("All done.")
	if got := again.app.current.Peek().turns.Peek()[0].prompt; got != prompt || calls.Load() != 1 {
		t.Fatalf("opened %q, title calls %d", got, calls.Load())
	}
}
