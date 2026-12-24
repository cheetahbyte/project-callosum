package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

func TestAssistantAvatarRefreshDuringChat(t *testing.T) {
	for _, name := range []string{"local", "hosted"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			back, label, interval := f.back, "callo", assistantPoll
			var id string
			var remote *box
			if name == "hosted" {
				remote = f.box()
				back, id, label, interval = remote.back, remote.id, "mini on MiniPC", hostPoll
			} else {
				id = f.assistant()
			}
			if err := back.runtime(back.home).SetAssistantAvatarJSON(t.Context(), id, `{"shape":"mug","material":"fluffy","color":"#5e853a"}`); err != nil {
				t.Fatal(err)
			}
			var w *window
			if remote != nil {
				w = f.paired(remote)
			} else {
				w = f.open()
			}
			opened := w.Now()
			w.shows(label)
			w.click(label)
			c := w.app.current.Peek()
			look := c.look.Peek()
			if look.Shape != "mug" {
				t.Fatalf("initial avatar = %+v", look)
			}
			avatarPath := filepath.Join(back.dataDir, history.AssistantDir, id, "avatar.json")
			writeAvatar := func(text string) {
				t.Helper()
				if err := os.WriteFile(avatarPath, []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			release := f.hold()
			w.send("Good morning")
			w.until("accepted run", func() bool {
				live := c.live.Peek()
				return live != nil && live.runID != ""
			})
			writeAvatar(`{`)
			release()
			w.shows("Hello ada.")
			w.shows("avatar.json")
			if elapsed := w.Now().Sub(opened); elapsed >= interval {
				t.Fatalf("avatar refresh waited for the %s poll", interval)
			}
			if c.avatarProblem.Peek() == "" || c.look.Peek() != look {
				t.Fatalf("problem = %q, displayed avatar = %+v (was %+v)", c.avatarProblem.Peek(), c.look.Peek(), look)
			}
			w.until("completed turn", func() bool { return c.live.Peek() == nil })
			w.send("Another message while avatar.json is invalid")
			w.until("another completed turn", func() bool {
				turns := c.turns.Peek()
				return len(turns) == 2 && c.live.Peek() == nil && turns[1].outcome.Peek() == outcomeCompleted
			})

			w.until("the refresh after the second turn", func() bool {
				if remote == nil {
					return !w.app.assistantsPoll.reading
				}
				return !w.app.host(remote.addr).poll.reading
			})
			writeAvatar(`{"shape":"sprout","material":"soft","color":"#3030ab"}`)
			w.Advance(interval)
			w.until("repaired avatar via poll", func() bool {
				return c.look.Peek().Shape == "sprout" && c.avatarProblem.Peek() == "" && !w.HasText("Avatar:")
			})
		})
	}
}

func TestAssistantReadQueuesOneFreshReadAfterATurnOrApply(t *testing.T) {
	var r assistantRead
	if !r.start(false) || r.start(false) || r.superseded() {
		t.Fatal("routine polls should not supersede each other")
	}
	first, second := r.start(true), r.start(true)
	if first || second || !r.superseded() {
		t.Fatal("completion should supersede an in-flight read without starting a concurrent read")
	}
	if !r.start(false) || r.superseded() {
		t.Fatal("completion should queue just one fresh read")
	}
}
