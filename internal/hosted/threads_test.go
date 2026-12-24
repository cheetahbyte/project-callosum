//go:build darwin || linux

package hosted_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/hosted/client"
	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
	"github.com/cheetahbyte/project-callosum/internal/runtime"
)

func TestPairedClientAnswersAQuestionOnce(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(n int, s *somaSession) {
		s.start()
		if n == 0 {
			s.toolCall("ask", "ask_user", `{"question":"Which day?","options":[{"id":"mon","label":"Monday"},{"id":"fri","label":"Friday"}],"recommended":"fri","reason":"More time"}`)
			return
		}
		s.answer("Friday it is.")
	})
	h := e.servePersonal()
	ada := createHosted(ctx, t, h.rt, "ada")
	phone := remoteClient(t, h.base, e.pairDevice(ctx, "phone"))
	info, err := phone.Host(ctx)
	if err != nil || !info.Questions {
		t.Fatalf("host = %+v, %v; want one that takes questions", info, err)
	}
	sent, err := phone.SendAssistantChat(ctx, ada.ID, wire.AssistantChatRequest{RequestID: "plan", Prompt: "Plan the release", Questions: true})
	if err != nil {
		t.Fatal(err)
	}
	var q runtime.UserQuestion
	for q.ID == "" {
		view, readErr := phone.Questions(ctx)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(view.Questions) > 0 {
			q = view.Questions[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	if q.ConversationID != sent.Run.ConversationID || q.Question != "Which day?" || q.Recommended != "fri" {
		t.Fatalf("question = %+v", q)
	}
	wantCode(t, "unknown option", phone.Answer(ctx, q.ID, runtime.UserAnswer{OptionID: "sun"}), wire.CodeInvalidRequest)
	if err = phone.Answer(ctx, q.ID, runtime.UserAnswer{OptionID: "fri"}); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "second answer", phone.Answer(ctx, q.ID, runtime.UserAnswer{OptionID: "mon"}), wire.CodeQuestionUnavailable)
	view, err := phone.Follow(ctx, sent.Run.RunID, client.Latest(), func(wire.Frame) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wantEnded(t, view, sent.Run.RunID, "Friday it is.", "completed")
}

func TestPairedClientReadsProjectChatsOfOtherCheckouts(t *testing.T) {
	ctx := testCtx(t)
	e := newDurableEnv(t, func(_ int, s *somaSession) {
		s.start()
		s.answer("Done.")
	})
	h := e.servePersonal()
	ada := createHosted(ctx, t, h.rt, "ada")
	phone := remoteClient(t, h.base, e.pairDevice(ctx, "phone"))
	main := say(ctx, t, phone, ada.ID, "hello", "Hi")
	if _, err := phone.Follow(ctx, main.RunID, client.Latest(), func(wire.Frame) error { return nil }); err != nil {
		t.Fatal(err)
	}

	project := filepath.Join(e.workspace, "garden")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	other := *e
	other.workspace, other.path = project, filepath.Join(shortDir(t), "p.sock")
	other.serve(other.runtime(runtime.Seams{}))
	local := client.New(other.path)
	started, err := local.Start(ctx, wire.StartRequest{RequestID: "plant", Prompt: "Plant tulips"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = local.Follow(ctx, started.Run.RunID, client.Latest(), func(wire.Frame) error { return nil }); err != nil {
		t.Fatal(err)
	}

	list, err := phone.ProjectThreads(ctx)
	if err != nil || len(list.Threads) != 1 {
		t.Fatalf("threads = %s, %v; want the project chat alone", dump(list), err)
	}
	if got := list.Threads[0]; got.ID != started.Run.ConversationID || got.Project != "garden" || got.Title != "Plant tulips" || got.State != "completed" {
		t.Fatalf("thread = %+v", got)
	}
	chat, err := phone.Thread(ctx, list.Threads[0].ID)
	if err != nil || len(chat.Turns) != 1 || chat.Turns[0].Prompt != "Plant tulips" || chat.Turns[0].Answer != "Done." {
		t.Fatalf("chat = %s, %v", dump(chat), err)
	}
	_, err = phone.Thread(ctx, "00000000000000000000000000000000")
	wantCode(t, "unknown conversation", err, wire.CodeUnknownConversation)
}
