package runtime_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestDisconnectedCodingChatContinuesWithoutReplayingItsLostOperation(t *testing.T) {
	s := setupTwoProjects(t)
	var mu sync.Mutex
	var conversation, status, continued string
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		mu.Lock()
		defer mu.Unlock()
		last := lastText(req)
		control := func(id, action, message string) string {
			return calls(callBlock(id, "coding_chat", fmt.Sprintf(`{"action":%q,"conversation_id":%q,"run_id":"","message":%q}`, action, conversation, message)))
		}
		if strings.Contains(req.System, "CRUMBLE-GUIDE") {
			switch {
			case strings.Contains(last, "Finish the changelog"):
				var text strings.Builder
				for _, m := range req.Messages {
					for _, b := range m.Blocks {
						text.WriteString(b.Text + "\n")
					}
				}
				continued = text.String()
				return answer("Changelog finished")
			case strings.Contains(last, "Lose this turn"):
				return calls(callBlock("lost", "list", `{"path":"."}`))
			}
			return answer("Draft ready")
		}
		switch {
		case strings.HasSuffix(last, "Start work"):
			return calls(startWork("work", s.crumble.ID, "Draft release"))
		case strings.HasSuffix(last, "Check work"):
			return control("status", "status", "")
		case strings.HasSuffix(last, "Continue work"):
			return control("next", "continue", "Finish the changelog")
		}
		if got := resultOf(req, "status"); got != "" && status == "" {
			status = got
		}
		return answer("Noted")
	})
	send := func(message string) {
		t.Helper()
		if _, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, message, runtime.AgentRunOptions{Model: gateway.model()}); err != nil {
			t.Fatal(err)
		}
	}
	send("Start work")
	view, err := s.chat.ReadAssistantChat(t.Context(), s.assistant.ID)
	if err != nil || len(view.Turns) == 0 || len(view.Turns[0].ProjectWork) != 1 {
		t.Fatalf("linked work = %+v, %v", view, err)
	}
	work := view.Turns[0].ProjectWork[0]
	mu.Lock()
	conversation = work.ConversationID
	mu.Unlock()

	crashing := runtime.New(runtime.Options{DataDir: s.data, Workspace: work.Workspace, Seams: runtime.Seams{Barrier: func(stage string) {
		if stage == "after-intent" {
			panic(lifeCrash{})
		}
	}}})
	func() {
		defer func() {
			if got := recover(); got != (lifeCrash{}) {
				t.Fatalf("crash seam: %v", got)
			}
		}()
		_, _ = crashing.Run(deadline(t), runtime.Request{Model: gateway.model(), Prompt: "Lose this turn", Conversation: work.ConversationID}, nil)
	}()

	send("Check work")
	var got struct {
		State, Failure, Next string
		Unconfirmed          int `json:"unconfirmed_operations"`
	}
	mu.Lock()
	raw := status
	mu.Unlock()
	if err = json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("status %q: %v", raw, err)
	}
	if got.State != "disconnected" || got.Failure == "" || got.Unconfirmed != 1 || !strings.Contains(got.Next, "verify their state") {
		t.Errorf("status = %s", raw)
	}

	send("Continue work")
	reopened := runtime.New(runtime.Options{DataDir: s.data, Workspace: work.Workspace})
	saved, err := reopened.ReadConversation(t.Context(), work.ConversationID)
	if err != nil || len(saved.Turns) != 3 || saved.Turns[0].Answer != "Draft ready" || saved.Turns[1].Outcome != "interrupted" || saved.Turns[2].Answer != "Changelog finished" {
		t.Fatalf("continued chat = %+v, %v", saved, err)
	}
	rec, err := reopened.RunRecord(t.Context(), saved.Turns[2].RunID)
	if err != nil || len(operations(rec)) != 0 {
		t.Errorf("continuation operations = %v, %v; want none replayed", operations(rec), err)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, want := range []string{"Draft ready", "Lose this turn"} {
		if !strings.Contains(continued, want) {
			t.Errorf("continuation lacks %q: %s", want, continued)
		}
	}
}
