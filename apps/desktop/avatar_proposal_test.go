package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo/ui"

	"github.com/cheetahbyte/project-callosum/internal/history"
)

const testAvatarV2 = `{"version":2,"id":"test-moss","name":"Test Moss","body":{"path":"M10 10H90V90H10Z"},"eyes":{"x":50,"y":50,"spacing":20,"scale":1},"palette":{"body":"#5e853a","red":"#f00"},"features":[{"id":"cap","path":"M20 20H80V31H20Z","fill":"red"}],"material":"fluffy"}`

func TestAvatarProposalOnlyInAssistantRepliesWithClosedValidFences(t *testing.T) {
	for _, tc := range []struct {
		name, text, assistant string
		want                  bool
	}{
		{"assistant", "```avatar\n" + testAvatarV2 + "\n```\n", "id", true},
		{"open fence", "```avatar\n" + testAvatarV2, "id", false},
		{"invalid", "```avatar\n{}\n```", "id", false},
		{"ordinary code", "```json\n" + testAvatarV2 + "\n```", "id", false},
		{"project chat", "```avatar\n" + testAvatarV2 + "\n```", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &app{chatMD: messengerMarkdown()}
			c := newChat()
			c.assistant = tc.assistant
			text, done := ui.NewSignal(tc.text), ui.NewSignal(false)
			w := ui.NewTester(func() { a.messengerReply(c, text.Get, done.Get) }, 600, 400)
			w.Advance(time.Second)
			if got := w.HasText("Proposed avatar"); got != tc.want {
				t.Fatalf("preview = %t, want %t; shown: %q", got, tc.want, w.Texts())
			}
			if tc.name == "open fence" {
				text.Set(tc.text + "\n```\n")
				done.Set(true)
				w.Advance(time.Second)
				if !w.HasText("Proposed avatar") {
					t.Fatalf("no preview after closing the fence: %q", w.Texts())
				}
			}
		})
	}
}

func TestAvatarProposalAppliesAndSurvivesRelaunch(t *testing.T) {
	f := newFixture(t)
	id := f.assistant()
	f.mu.Lock()
	f.script = func(wire.StreamRequest) string {
		return fmt.Sprintf(`{"role":"assistant","blocks":[{"type":"text","text":%q}],"stopReason":"stop"}`, "Try this:\n\n```avatar\n"+testAvatarV2+"\n```\n")
	}
	f.mu.Unlock()
	w := f.open()
	w.shows("callo")
	w.click("callo")
	w.send("Propose a look")
	w.shows("Proposed avatar")
	rt := f.back.runtime(f.back.home)
	before, err := rt.ReadAssistantByID(t.Context(), id)
	if err != nil || before.Assistant.Avatar.Chosen {
		t.Fatalf("preview must not save: %+v, %v", before.Assistant.Avatar, err)
	}
	w.click("Apply avatar: Test Moss")
	w.shows("Current avatar")
	saved, err := rt.ReadAssistantByID(t.Context(), id)
	look := saved.Assistant.Avatar
	if err != nil || !look.Chosen || look.CustomAvatar == nil || look.Version != 2 || look.ID != "test-moss" || len(look.Features) != 1 || look.Color != "#5e853a" {
		t.Fatalf("wrong saved look: %+v, %v", look, err)
	}
	c := w.app.current.Peek()
	w.until("the refresh after Apply", func() bool { return !w.app.assistantsPoll.reading })
	path := filepath.Join(f.back.dataDir, history.AssistantDir, id, "avatar.json")
	if err := os.WriteFile(path, []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Advance(assistantPoll)
	w.until("avatar problem", func() bool { return c.avatarProblem.Peek() != "" })
	w.click("Apply avatar: Test Moss")
	w.shows("Current avatar")
	if c.avatarProblem.Peek() != "" {
		t.Fatalf("Apply did not clear the avatar problem: %s", c.avatarProblem.Peek())
	}

	again := f.open()
	again.shows("callo")
	again.click("callo")
	again.shows("Current avatar")
}
