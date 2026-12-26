package main

import (
	"strings"
	"testing"

	"github.com/cheetahbyte/soma/pkg/wire"
	"github.com/egoist/mygo/ui"
)

func lastPrompt(r wire.Request) string {
	var text strings.Builder
	for _, block := range r.Messages[len(r.Messages)-1].Blocks {
		text.WriteString(block.Text)
	}
	return text.String()
}

type sideFixture struct {
	*fixture
	release, releaseSide func()
	tools                chan int
}

// workingChat holds the reply to "Main work", and any reply to a prompt that
// ends in "slowly", while everything else is answered at once.
func workingChat(t *testing.T) (*sideFixture, *window, *chat) {
	t.Helper()
	f := &sideFixture{fixture: newFixture(t), tools: make(chan int, 16)}
	main, side := make(chan struct{}), make(chan struct{})
	f.release, f.releaseSide = closer(t, main), closer(t, side)
	f.script = func(r wire.StreamRequest) string {
		text := "Main done."
		if prompt := lastPrompt(r.Request); prompt == "Main work" {
			<-main
		} else {
			if strings.HasSuffix(prompt, "slowly") {
				<-side
			}
			f.tools <- len(r.Request.Tools)
			text = "Side answer."
		}
		return `{"role":"assistant","blocks":[{"type":"text","text":"` + text + `"}],"stopReason":"stop"}`
	}
	w := f.open()
	w.send("Main work")
	c := w.app.current.Peek()
	w.until("accepted", func() bool { return c.live.Peek() != nil && c.live.Peek().runID != "" })
	return f, w, c
}

func closer(t *testing.T, ch chan struct{}) func() {
	t.Helper()
	closed := false
	done := func() {
		if !closed {
			closed = true
			close(ch)
		}
	}
	t.Cleanup(done)
	return done
}

func (w *window) snapshotModes(name string) {
	w.t.Helper()
	for _, mode := range []string{"light", "dark"} {
		w.app.prefs.mode.Set(mode)
		w.app.applyTheme()
		w.snapshot(name + "-" + mode)
	}
}

func (w *window) answered(c *chat, turns int) {
	w.t.Helper()
	w.until("side answer", func() bool {
		all := c.turns.Peek()
		return len(all) == turns && all[turns-1].outcome.Peek() == outcomeCompleted && c.live.Peek() == nil
	})
}

func TestSideChatAnswersContinuesAndReopensWhileTheMainChatWorks(t *testing.T) {
	f, w, c := workingChat(t)
	w.send("/side What is it doing?")
	w.until("side tab", func() bool { return c.tab.Peek() != nil && c.tab.Peek().kind == tabSide })
	side := c.tab.Peek().side
	w.answered(side, 1)
	if c.draft.Peek() != "" || !w.Focused("Side chat message") {
		t.Errorf("draft %q, side composer focused %v", c.draft.Peek(), w.Focused("Side chat message"))
	}
	w.Type("And next?")
	w.Key(0, ui.KeyEnter)
	w.answered(side, 2)
	w.snapshotModes("side-chat")
	for range 2 {
		if n := <-f.tools; n != 0 {
			t.Errorf("a side request offers %d tools", n)
		}
	}
	if c.live.Peek() == nil || len(c.turns.Peek()) != 1 || len(c.live.Peek().steering.Peek()) != 0 {
		t.Fatal("the side chat changed the main chat")
	}
	f.release()
	w.until("main answer", func() bool { return c.live.Peek() == nil })

	again := f.open()
	again.until("only the main chat in the sidebar", func() bool {
		threads := again.app.threads.Peek()
		return len(threads) == 1 && threads[0].ID == c.id.Peek()
	})
	again.click("Main work")
	again.shows("Main done.")
	again.click("Show tabs")
	again.shows("Open side chat What is it doing?")
	again.snapshot("side-chat-saved")
	again.click("Open side chat What is it doing?")
	again.shows("And next?")
	reopened := again.app.current.Peek().tab.Peek().side
	again.Type("Still there?")
	again.Key(0, ui.KeyEnter)
	again.answered(reopened, 3)
	parent, err := f.back.conversation(t.Context(), f.project, c.id.Peek())
	if err != nil || len(parent.Turns) != 1 || parent.Turns[0].Answer != "Main done." {
		t.Fatalf("main chat = %+v, %v", parent, err)
	}
}

func TestEmptySideChatIsFocusedAndSendsItsFirstQuestion(t *testing.T) {
	_, w, c := workingChat(t)
	w.click("Show tabs")
	w.click("Open Side chat")
	w.shows("Ask a follow-up here without interrupting the main chat")
	if !w.Focused("Side chat message") {
		t.Error("the side composer has no focus")
	}
	w.snapshotModes("side-chat-empty")
	w.Type("What changed?")
	w.Key(0, ui.KeyEnter)
	w.answered(c.tab.Peek().side, 1)
	if c.live.Peek() == nil {
		t.Error("the main chat stopped")
	}
}

func TestStoppingASideReplyLeavesTheMainChatWorking(t *testing.T) {
	f, w, c := workingChat(t)
	w.send("/side Think slowly")
	w.until("side tab", func() bool { return c.tab.Peek() != nil && c.tab.Peek().kind == tabSide })
	side := c.tab.Peek().side
	w.app.stop(side)
	w.until("stopped side reply", func() bool { return side.live.Peek() == nil })
	if got := side.turns.Peek()[0].outcome.Peek(); got != "cancelled" {
		t.Errorf("side outcome = %q", got)
	}
	if c.live.Peek() == nil {
		t.Fatal("the main chat stopped too")
	}
	f.release()
	w.until("main answer", func() bool { return c.live.Peek() == nil })
	if got := c.turns.Peek()[0].outcome.Peek(); got != outcomeCompleted {
		t.Errorf("main outcome = %q", got)
	}
}

func TestSideChatWithoutLiveWorkKeepsItsDraft(t *testing.T) {
	f, w, c := workingChat(t)
	f.release()
	w.until("main answer", func() bool { return c.live.Peek() == nil })
	w.click("Show tabs")
	w.click("Open Side chat")
	w.Type("Too late?")
	w.Key(0, ui.KeyEnter)
	w.shows(sideNeedsWork)
	side := c.tab.Peek().side
	if side.draft.Peek() != "Too late?" || len(side.turns.Peek()) != 0 {
		t.Errorf("draft %q with %d turns", side.draft.Peek(), len(side.turns.Peek()))
	}
	sides, err := f.back.sideChats(t.Context(), f.project, c.id.Peek())
	if err != nil || len(sides) != 0 {
		t.Errorf("recorded side chats: %+v, %v", sides, err)
	}
}

func TestRefusedSideQuestionStaysInTheMainDraft(t *testing.T) {
	_, w, c := workingChat(t)
	c.live.Peek().runID = "0123456789abcdef"
	w.send("/side Whose run?")
	w.shows("Not sent.")
	if c.draft.Peek() != "/side Whose run?" || len(c.tabs.Peek()) != 0 {
		t.Errorf("draft %q with %d tabs", c.draft.Peek(), len(c.tabs.Peek()))
	}
}
