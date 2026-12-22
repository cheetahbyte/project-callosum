package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cheetahbyte/project-callosum/internal/hosted/wire"
)

// A host from before skills must not be sent the message without its skill.
func TestSkillIsNotSentToAHostThatTakesNone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("the host was sent %s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"instance_id":"old","durable":true,"attachments":true}`)) // a failed write fails the request
	}))
	defer srv.Close()
	c := New("")
	c.base, c.http = srv.URL, srv.Client()
	if _, err := c.SendAssistantChat(t.Context(), "ada", wire.AssistantChatRequest{RequestID: "one", Prompt: "Look", Skill: "review"}); !errors.Is(err, ErrNoSkills) {
		t.Fatalf("send = %v, want ErrNoSkills", err)
	}
}
