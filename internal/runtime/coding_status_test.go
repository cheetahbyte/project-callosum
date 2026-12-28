package runtime_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cheetahbyte/project-callosum/internal/runtime"
	"github.com/cheetahbyte/soma/pkg/wire"
)

func TestCodingChatStatusExplainsAFailureAndContinuesSavedWork(t *testing.T) {
	s := setupTwoProjects(t)
	var mu sync.Mutex
	var conversation, status string
	gateway := newScripted(t, func(_ int, req wire.Request) string {
		mu.Lock()
		defer mu.Unlock()
		last := lastText(req)
		control := func(id, action, message string) string {
			return calls(callBlock(id, "coding_chat", fmt.Sprintf(`{"action":%q,"conversation_id":%q,"run_id":"","message":%q}`, action, conversation, message)))
		}
		switch {
		case strings.HasSuffix(last, "Start work"):
			return calls(startWork("work", s.crumble.ID, "Draft release"))
		case strings.HasSuffix(last, "Check work"):
			return control("status", "status", "")
		case strings.HasSuffix(last, "Continue work"):
			return control("next", "continue", "Finish the changelog")
		case last == "Finish the changelog":
			return answer("Changelog finished")
		case strings.Contains(req.System, "CRUMBLE-GUIDE"):
			return "error:upstream-secret-detail"
		}
		if got := resultOf(req, "status"); got != "" && status == "" {
			status = got
		}
		return answer("Noted")
	})
	send := func(message string) error {
		_, err := s.chat.AssistantChat(deadline(t), s.assistant.ID, message, runtime.AgentRunOptions{Model: gateway.model()})
		return err
	}
	t.Logf("start: %v", send("Start work"))
	view, err := s.chat.ReadAssistantChat(t.Context(), s.assistant.ID)
	if err != nil || len(view.Turns) == 0 || len(view.Turns[0].ProjectWork) != 1 {
		t.Fatalf("linked work = %+v, %v", view, err)
	}
	mu.Lock()
	conversation = view.Turns[0].ProjectWork[0].ConversationID
	mu.Unlock()
	if err = send("Check work"); err != nil {
		t.Fatal(err)
	}
	var got struct {
		State, Outcome, Failure, Next string
		LastActivity                  time.Time `json:"last_activity"`
	}
	mu.Lock()
	raw := status
	mu.Unlock()
	if err = json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("status %q: %v", raw, err)
	}
	t.Logf("status: %s", raw)
	if got.State != "failed" || got.Outcome != "failed" || got.Failure == "" || got.Next == "" || got.LastActivity.IsZero() {
		t.Errorf("status = %s", raw)
	}
	if strings.Contains(raw, "upstream-secret-detail") {
		t.Errorf("status exposes provider text: %s", raw)
	}
	reopened := runtime.New(runtime.Options{DataDir: s.data, Workspace: view.Turns[0].ProjectWork[0].Workspace})
	saved, err := reopened.ReadConversation(t.Context(), conversation)
	if err != nil || len(saved.Turns) != 1 || saved.Turns[0].Failure != got.Failure {
		t.Fatalf("reloaded turn = %+v, %v; want failure %q", saved, err, got.Failure)
	}
	if err = send("Continue work"); err != nil {
		t.Fatal(err)
	}
	saved, err = reopened.ReadConversation(t.Context(), conversation)
	if err != nil || len(saved.Turns) != 2 || saved.Turns[0].Outcome != "failed" || saved.Turns[1].Answer != "Changelog finished" || saved.Turns[1].Failure != "" {
		t.Fatalf("continued chat = %+v, %v", saved, err)
	}
}
